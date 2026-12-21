"""Authenticated loopback RPC and gRPC checks using the actual Hermes client."""
from contextlib import contextmanager
import json
import os
from pathlib import Path
import select
import socket
import socketserver
import ssl
import subprocess
import tempfile
import threading


class Forward(socketserver.BaseRequestHandler):
    def handle(self):
        self.request.settimeout(10)
        try:
            incoming = self.server.context.wrap_socket(self.request, server_side=True)
        except ssl.SSLError:
            self.server.rejected.set()
            return
        with incoming, socket.create_connection(("127.0.0.1", self.server.port), timeout=10) as local:
            if self.server.protocol == "h2" and incoming.selected_alpn_protocol() != "h2":
                return
            while True:
                ready = [incoming] if incoming.pending() else select.select([incoming, local], [], [], 10)[0]
                if not ready:
                    return
                for source in ready:
                    try:
                        data = source.recv(65536)
                        if not data:
                            return
                        if source is incoming:
                            self.server.received.set()
                            local.sendall(data)
                        else:
                            incoming.sendall(data)
                    except (ConnectionError, ssl.SSLError):
                        return


@contextmanager
def endpoint(folder, port, protocol):
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    context.load_cert_chain(folder / "server.pem", folder / "server.key")
    context.set_alpn_protocols([protocol])
    with socketserver.ThreadingTCPServer(("127.0.0.1", 0), Forward) as server:
        server.daemon_threads = True
        server.port, server.protocol, server.context = port, protocol, context
        server.received, server.rejected = threading.Event(), threading.Event()
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            yield server
        finally:
            server.shutdown()
            thread.join()


def certificates(folder):
    def openssl(*args):
        subprocess.run(["openssl", *args], cwd=folder, check=True, capture_output=True, timeout=20)
    openssl("req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1", "-subj", "/CN=Local Hermes test CA",
            "-addext", "basicConstraints=critical,CA:TRUE", "-keyout", "ca.key", "-out", "ca.pem")
    openssl("req", "-newkey", "rsa:2048", "-nodes", "-subj", "/CN=localhost",
            "-keyout", "server.key", "-out", "server.csr")
    (folder / "extensions").write_text("subjectAltName=DNS:localhost\nextendedKeyUsage=serverAuth\n")
    openssl("x509", "-req", "-in", "server.csr", "-CA", "ca.pem", "-CAkey", "ca.key",
            "-CAcreateserial", "-days", "1", "-extfile", "extensions", "-out", "server.pem")


def verify_tls(chain, peer, client):
    # Disposable CA lives only in this subprocess environment. Never install a trust anchor.
    with tempfile.TemporaryDirectory(dir=chain.directory) as tmp:
        folder = Path(tmp)
        certificates(folder)
        with endpoint(folder, chain.rpc, "http/1.1") as rpc, endpoint(folder, chain.grpc, "h2") as grpc:
            for bad in (None, rpc, grpc):
                config = chain.config()
                for proxy, port in ((rpc, chain.rpc), (grpc, chain.grpc)):
                    host = "127.0.0.1" if proxy is bad else "localhost"
                    config = config.replace(f"http://127.0.0.1:{port}", f"https://{host}:{proxy.server_address[1]}")
                    proxy.rejected.clear()
                    proxy.received.clear()
                path = folder / "tls.toml"
                path.write_text(config)
                result = subprocess.run([chain.directory / "hermes", "--config", path, "--json",
                                         "query", "clients", "--host-chain", chain.id], cwd=chain.directory,
                                        env=dict(os.environ, HOME=str(chain.directory), SSL_CERT_FILE=str(folder / "ca.pem"),
                                                 SSL_CERT_DIR="", NO_PROXY="127.0.0.1,localhost", no_proxy="127.0.0.1,localhost"),
                                        capture_output=True, text=True, timeout=30)
                if bad is not None:
                    if result.returncode == 0 or not bad.rejected.wait(2) or bad.received.is_set():
                        raise RuntimeError(f"Hermes failed certificate mismatch check on {bad.protocol}")
                    continue
                if result.returncode or not rpc.received.is_set() or not grpc.received.is_set():
                    raise RuntimeError(f"Hermes TLS query failed: {result.stdout[-500:]} {result.stderr[-500:]}")
                response = json.loads(result.stdout.strip().splitlines()[-1])
                if response.get("status") != "success" or response.get("result") != [
                        {"client_id": client, "chain_id": peer.id}]:
                    raise RuntimeError(f"incorrect TLS client query response: {response}")
    return {"rpc": "https", "grpc": "h2", "hostname_mismatch_rejected": True}
