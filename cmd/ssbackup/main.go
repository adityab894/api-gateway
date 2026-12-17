// Command ssbackup transfers authenticated encrypted dumps to a signed HTTPS object URL.
package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"
)

const chunk = 1 << 20

func makeAEAD(key, salt []byte) (cipher.AEAD, error) {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("SchemaSync dump v1"))
	mac.Write(salt)
	block, err := aes.NewCipher(mac.Sum(nil))
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func transform(dst io.Writer, src io.Reader, key []byte, encrypt bool) error {
	header := make([]byte, 36)
	if encrypt {
		copy(header, "SSD1")
		if _, err := rand.Read(header[4:]); err != nil {
			return err
		}
		if _, err := dst.Write(header); err != nil {
			return err
		}
	} else if _, err := io.ReadFull(src, header); err != nil || string(header[:4]) != "SSD1" {
		return errors.New("invalid header")
	}
	aead, err := makeAEAD(key, header[4:])
	if err != nil {
		return err
	}
	data := make([]byte, chunk+aead.Overhead())
	var nonce [12]byte
	var size [4]byte
	for index := uint64(0); ; index++ {
		binary.BigEndian.PutUint64(nonce[4:], index)
		var n int
		if encrypt {
			n, err = io.ReadFull(src, data[:chunk])
			if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
				return err
			}
			binary.BigEndian.PutUint32(size[:], uint32(n))
			if _, err := dst.Write(size[:]); err != nil {
				return err
			}
			sealed := aead.Seal(data[:0], nonce[:], data[:n], size[:])
			if _, err := dst.Write(sealed); err != nil {
				return err
			}
		} else {
			if _, err := io.ReadFull(src, size[:]); err != nil {
				return fmt.Errorf("incomplete backup: %w", err)
			}
			if binary.BigEndian.Uint32(size[:]) > chunk {
				return errors.New("invalid chunk")
			}
			n = int(binary.BigEndian.Uint32(size[:]))
			packet := data[:n+aead.Overhead()]
			if _, err := io.ReadFull(src, packet); err != nil {
				return err
			}
			clear, err := aead.Open(data[:0], nonce[:], packet, size[:])
			if err != nil {
				return err
			}
			if _, err := dst.Write(clear); err != nil {
				return err
			}
		}
		if n == 0 {
			if index == 0 {
				return errors.New("empty dump")
			}
			if !encrypt {
				if _, err := io.ReadFull(src, data[:1]); err != io.EOF {
					return errors.New("trailing data")
				}
			}
			return nil
		}
	}
}

// A verified download must match the original ciphertext digest from the backup log.
func transfer(ctx context.Context, client *http.Client, mode, path, endpoint string, key, expected []byte) ([]byte, error) {
	hash := sha256.New()
	if mode == "push" {
		src, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer src.Close()
		tmp, err := os.CreateTemp("", "ss-encrypted-*")
		if err != nil {
			return nil, err
		}
		defer os.Remove(tmp.Name())
		defer tmp.Close()
		if err := transform(io.MultiWriter(tmp, hash), src, key, true); err != nil {
			return nil, err
		}
		length, err := tmp.Seek(0, io.SeekCurrent)
		if err != nil {
			return nil, err
		}
		if _, err = tmp.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, "PUT", endpoint, tmp)
		if err != nil {
			return nil, err
		}
		req.ContentLength = length
		req.Header.Set("If-None-Match", "*")
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, errors.New("upload refused")
		}
		return hash.Sum(nil), nil
	}
	if mode != "pull" || len(expected) != 32 {
		return nil, errors.New("expected a trusted digest")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, errors.New("download refused")
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	success := false
	defer func() {
		file.Close()
		if !success {
			os.Remove(path)
		}
	}()
	if err := transform(file, io.TeeReader(resp.Body, hash), key, false); err != nil {
		return nil, err
	}
	if !bytes.Equal(expected, hash.Sum(nil)) {
		return nil, errors.New("wrong object")
	}
	if err := file.Sync(); err != nil {
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	success = true
	return hash.Sum(nil), nil
}

func main() {
	key, err := base64.StdEncoding.DecodeString(os.Getenv("SS_BACKUP_KEY"))
	endpoint := os.Getenv("SS_BACKUP_URL")
	u, e := url.Parse(endpoint)
	if len(os.Args) != 3 || err != nil || len(key) != 32 || e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		fmt.Fprintln(os.Stderr, "usage: ssbackup push|pull FILE with SS_BACKUP_KEY and signed HTTPS SS_BACKUP_URL")
		os.Exit(2)
	}
	expected, _ := base64.StdEncoding.DecodeString(os.Getenv("SS_BACKUP_DIGEST"))
	client := &http.Client{Timeout: time.Hour, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	sum, err := transfer(context.Background(), client, os.Args[1], os.Args[2], endpoint, key, expected)
	if err != nil {
		fmt.Fprintln(os.Stderr, "transfer failed: check permissions, object, digest and key")
		os.Exit(1)
	}
	fmt.Println(base64.StdEncoding.EncodeToString(sum))
}
