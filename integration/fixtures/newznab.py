#!/usr/bin/env python3
"""Serve a minimal Newznab indexer that offers the synthetic download."""

import argparse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

TITLE = "alice-wonderland-1865"
CAPS = """<?xml version="1.0" encoding="UTF-8"?>
<caps><server title="Scout fixture"/><limits max="100" default="100"/>
<searching><search available="yes" supportedParams="q"/></searching>
<categories><category id="7000" name="Books"/></categories></caps>"""


class Handler(BaseHTTPRequestHandler):
    """Answer capability, search and download requests."""

    nzb: bytes
    origin: str

    def do_GET(self) -> None:
        url = urlsplit(self.path)
        query = parse_qs(url.query)
        if url.path == "/getnzb":
            self.reply("application/x-nzb", self.nzb)
        elif query.get("t") == ["caps"]:
            self.reply("application/xml", CAPS.encode())
        else:
            self.reply("application/rss+xml", self.feed().encode())

    def feed(self) -> str:
        link = f"{self.origin}/getnzb?id=1"
        return f"""<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:newznab="http://www.newznab.com/DTD/2010/feeds/attributes/"><channel>
<title>Scout fixture</title>
<item><title>{TITLE}</title><guid>{link}</guid><link>{link}</link>
<pubDate>Tue, 01 Dec 2026 12:00:00 +0000</pubDate>
<enclosure url="{link}" length="1234" type="application/x-nzb"/>
<newznab:attr name="category" value="7000"/><newznab:attr name="size" value="1234"/>
</item></channel></rss>"""

    def reply(self, content_type: str, body: bytes) -> None:
        self.send_response(200)
        self.send_header("Content-Type", content_type)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--port", type=int, required=True)
    parser.add_argument("--nzb", type=Path, required=True)
    args = parser.parse_args()
    Handler.nzb = args.nzb.read_bytes()
    Handler.origin = f"http://127.0.0.1:{args.port}"
    with ThreadingHTTPServer(("127.0.0.1", args.port), Handler) as server:
        server.serve_forever()


if __name__ == "__main__":
    main()
