"""Local-only verification of the real scrape, rule, notification and receiver path."""
import http.server
import json
import os
import pathlib
import socket
import subprocess
import tempfile
import threading
import time
import urllib.request
import urllib.error

root = pathlib.Path(__file__).resolve().parents[1]
received = threading.Event()


class Receiver(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        payload = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        for alert in payload["alerts"]:
            if alert["status"] == "firing" and alert["labels"]["alertname"] == "SchemaSyncGateErrors":
                received.set()
        self.send_response(200)
        self.end_headers()

    def log_message(self, *args):
        pass


def address():
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return "127.0.0.1:" + str(s.getsockname()[1])


def run(gate):
    if not gate.startswith("127.0.0.1:") or not gate[10:].isdigit():
        raise ValueError("local receiver only")
    tools = root / "bin"
    prom = tools / "prometheus-3.5.0.windows-amd64"
    am = tools / "alertmanager-0.28.1.windows-amd64"
    jobs = []
    client = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    with tempfile.TemporaryDirectory() as tmp, http.server.HTTPServer(("127.0.0.1", 0), Receiver) as receiver:
        folder = pathlib.Path(tmp)
        token = os.environ["SCHEMASYNC_TOKEN"]
        (folder / "gate_token").write_text(token)
        (folder / "alert_webhook").write_text(f"http://127.0.0.1:{receiver.server_port}/alerts")
        promaddr, amaddr = address(), address()
        for name in ["prometheus.yml", "alerts.yml", "alertmanager.yml"]:
            data = (root / "ops" / name).read_text().replace("/run/secrets/", "./")
            data = data.replace("127.0.0.1:8787", gate).replace("127.0.0.1:9093", amaddr)
            (folder / name).write_text(data.replace("15s", "2s").replace("group_wait: 10s", "group_wait: 1s"))
        options = dict(cwd=tmp, creationflags=subprocess.CREATE_NO_WINDOW,
                       env={k: v for k, v in os.environ.items() if k.upper() in ("SYSTEMROOT","PATH","TEMP","TMP","WINDIR")})
        subprocess.run([prom/"promtool.exe", "check", "config", "prometheus.yml"], check=True, **options)
        subprocess.run([am/"amtool.exe", "check-config", "alertmanager.yml"], check=True, **options)
        threading.Thread(target=receiver.serve_forever, daemon=True).start()
        try:
            with (folder/"services.log").open("w") as log:
                for exe, addr, args in [(am/"alertmanager.exe",amaddr,["--cluster.listen-address="]),
                                        (prom/"prometheus.exe",promaddr,[])]:
                    jobs.append(subprocess.Popen([exe,"--web.listen-address="+addr,*args],
                                                 stdout=log,stderr=log,**options))
                deadline = time.monotonic()+100
                while time.monotonic()<deadline and not received.wait(2):
                    if any(job.poll() is not None for job in jobs):
                        raise RuntimeError("monitor exited: "+(folder/"services.log").read_text()[-700:])
                    request = urllib.request.Request("http://"+gate+"/v1/gate?change=missing-drill",
                                                     headers={"Authorization":"Bearer "+token})
                    try:
                        client.open(request, timeout=5).close()
                    except urllib.error.HTTPError as error:
                        if error.code!=404:
                            raise
                if not received.is_set():
                    raise RuntimeError("no firing alert delivered")
                print("Prometheus -> Alertmanager -> local webhook verified")
        finally:
            receiver.shutdown()
            for job in jobs:
                job.terminate()
                job.wait(10)


if __name__ == "__main__":
    run(os.environ["SCHEMASYNC_ADDR"])
