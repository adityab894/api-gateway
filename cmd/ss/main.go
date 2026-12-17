// Command ss is the SchemaSync CLI for managing changes, consumers, and contract gates.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"schemasync/internal/config"
	"schemasync/internal/manifest"
	"schemasync/internal/model"
	"schemasync/internal/store"
	"schemasync/internal/store/postgres"
	"strings"
)

const (
	exitPass = 0
	exitFail = 1
	exitErr  = 2
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		printUsage()
		return exitErr
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if args[0] == "gate" {
		return runGate(ctx, args[1:])
	}
	if args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		printUsage()
		return exitPass
	}
	cfg, err := config.Load("")
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return exitErr
	}

	switch args[0] {
	case "change":
		return runChange(ctx, cfg, args[1:])
	case "consumer":
		return runConsumer(ctx, cfg, args[1:])
	case "manifest":
		return runManifest(ctx, cfg, args[1:])
	case "stream":
		return runStream(ctx, cfg, args[1:])
	case "evidence":
		return runImport(ctx, cfg, args[1:])
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", args[0])
		printUsage()
		return exitErr
	}
}

func openStore(ctx context.Context, cfg config.Config) (store.Store, func(), error) {
	pg, err := postgres.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, nil, err
	}
	return pg, pg.Close, nil
}

func runChange(ctx context.Context, cfg config.Config, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: ss change <create|list|show> [flags]")
		return exitErr
	}
	switch args[0] {
	case "create":
		fs := flag.NewFlagSet("change create", flag.ContinueOnError)
		id := fs.String("id", "", "change ID (e.g. CHG-0042)")
		asset := fs.String("asset", "", "asset URN (scheme://host/path)")
		from := fs.String("from", "", "old target name")
		to := fs.String("to", "", "new target name")
		approver := fs.String("approver", "", "change owner/approver")
		if err := fs.Parse(args[1:]); err != nil {
			return exitErr
		}
		if strings.TrimSpace(*id) == "" || len(*id) > 256 || *asset == "" || *to == "" {
			fmt.Fprintln(os.Stderr, "error: --id, --asset, and --to are required")
			return exitErr
		}
		if err := manifest.ValidateURN(*asset); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return exitErr
		}
		st, closeFn, err := openStore(ctx, cfg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return exitErr
		}
		defer closeFn()

		ch := model.Change{
			ID:        *id,
			AssetURN:  *asset,
			OldTarget: *from,
			NewTarget: *to,
			Phase:     model.PhaseExpand,
			Approver:  *approver,
		}
		if err := st.CreateChange(ctx, ch); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return exitErr
		}
		fmt.Printf("created change %s for %s\n", ch.ID, ch.AssetURN)
		return exitPass

	case "list":
		st, closeFn, err := openStore(ctx, cfg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return exitErr
		}
		defer closeFn()

		changes, err := st.ListChanges(ctx)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return exitErr
		}
		for _, ch := range changes {
			fmt.Printf("%s\t%s\t%s\t%s -> %s\n", ch.ID, ch.Phase, ch.AssetURN, ch.OldTarget, ch.NewTarget)
		}
		return exitPass

	case "show":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "usage: ss change show <id>")
			return exitErr
		}
		st, closeFn, err := openStore(ctx, cfg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return exitErr
		}
		defer closeFn()

		ch, err := st.GetChange(ctx, args[1])
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return exitErr
		}
		consumers, err := st.ListChangeConsumers(ctx, ch.ID)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return exitErr
		}
		fmt.Printf("Change: %s\nAsset:  %s\nTarget: %s -> %s\nPhase:  %s\nConsumers (%d):\n",
			ch.ID, ch.AssetURN, ch.OldTarget, ch.NewTarget, ch.Phase, len(consumers))
		for _, c := range consumers {
			fmt.Printf("  - %s\tstatus=%s\towner=%s\n", c.ConsumerName, c.Status, c.Owner)
		}
		return exitPass

	default:
		fmt.Fprintf(os.Stderr, "unknown change subcommand %q\n", args[0])
		return exitErr
	}
}

func runConsumer(ctx context.Context, cfg config.Config, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: ss consumer <add|status> [flags]")
		return exitErr
	}
	switch args[0] {
	case "add":
		fs := flag.NewFlagSet("consumer add", flag.ContinueOnError)
		changeID := fs.String("change", "", "change ID")
		name := fs.String("name", "", "consumer name")
		owner := fs.String("owner", "", "owner team")
		repo := fs.String("repo", "", "repository")

		if err := fs.Parse(args[1:]); err != nil {
			return exitErr
		}
		if strings.TrimSpace(*changeID) == "" || strings.TrimSpace(*name) == "" || strings.TrimSpace(*owner) == "" {
			fmt.Fprintln(os.Stderr, "error: --change, --name, and --owner are required")
			return exitErr
		}
		st, closeFn, err := openStore(ctx, cfg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return exitErr
		}
		defer closeFn()

		err = st.UpsertChangeConsumer(ctx, model.ChangeConsumer{
			ChangeID:     *changeID,
			ConsumerName: *name,
			Owner:        *owner,
			Repo:         *repo,
			Status:       model.StatusNotified,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return exitErr
		}
		fmt.Printf("registered consumer %s on %s\n", *name, *changeID)
		return exitPass

	case "status":
		fs := flag.NewFlagSet("consumer status", flag.ContinueOnError)
		changeID := fs.String("change", "", "change ID")
		name := fs.String("name", "", "consumer name")
		status := fs.String("status", "", "new status")
		if err := fs.Parse(args[1:]); err != nil {
			return exitErr
		}
		if *changeID == "" || *name == "" || *status == "" {
			fmt.Fprintln(os.Stderr, "error: --change, --name, and --status are required")
			return exitErr
		}
		if err := postgres.Transition(ctx, cfg.DatabaseURL, *changeID, *name, model.ConsumerStatus(*status)); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return exitErr
		}
		fmt.Printf("updated %s on %s to %s\n", *name, *changeID, *status)
		return exitPass

	default:
		fmt.Fprintf(os.Stderr, "unknown consumer subcommand %q\n", args[0])
		return exitErr
	}
}

func runManifest(ctx context.Context, cfg config.Config, args []string) int {
	if len(args) == 0 || args[0] != "scan" {
		fmt.Fprintln(os.Stderr, "usage: ss manifest scan --change <id> [--dir .]")
		return exitErr
	}
	fs := flag.NewFlagSet("manifest scan", flag.ContinueOnError)
	changeID := fs.String("change", "", "change ID")
	dir := fs.String("dir", ".", "root directory to scan")
	if err := fs.Parse(args[1:]); err != nil {
		return exitErr
	}
	if *changeID == "" {
		fmt.Fprintln(os.Stderr, "error: --change is required")
		return exitErr
	}

	manifests, err := manifest.Discover(*dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return exitErr
	}

	st, closeFn, err := openStore(ctx, cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return exitErr
	}
	defer closeFn()

	ch, err := st.GetChange(ctx, *changeID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return exitErr
	}

	var matched int
	for _, m := range manifests {
		for _, u := range m.Uses {
			if u.Asset != ch.AssetURN {
				continue
			}
			err := st.UpsertChangeConsumer(ctx, model.ChangeConsumer{
				ChangeID:     ch.ID,
				ConsumerName: m.Consumer,
				Owner:        m.Owner,
				Repo:         m.Repo,
				Status:       model.StatusNotified,
			})
			if err != nil {
				fmt.Fprintf(os.Stderr, "error: %v\n", err)
				return exitErr
			}
			matched++
			fmt.Printf("registered %s (owner: %s) from %s\n", m.Consumer, m.Owner, m.FilePath)
		}
	}
	fmt.Printf("scanned %d manifest(s), registered %d consumer(s) for %s\n", len(manifests), matched, ch.ID)
	return exitPass
}

func printUsage() {
	fmt.Fprintln(os.Stderr, `SchemaSync CLI (ss)

Usage:
  ss change create --id CHG-0042 --asset pg://db/schema.table.col --from old --to new
  ss change list
  ss change show <id>
  ss consumer add --change CHG-0042 --name svc --owner team
  ss consumer status --change CHG-0042 --name svc --status migrated
  ss manifest scan --change CHG-0042 [--dir .]
  ss stream --asset URN --source NAME [--consumer NAME] [--disable]
  ss evidence import < report.json
  ss gate [--quiet 336h] [--warn] <id>`)
}
