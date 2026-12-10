#!/usr/bin/env python3
"""Serve a synthetic NNTP article and seed its matching download fixtures."""

import argparse
import re
import socketserver
import zlib
from datetime import UTC, datetime
from email.utils import format_datetime
from pathlib import Path
from time import monotonic, sleep
from xml.etree import ElementTree as ET

GROUP = "alt.binaries.fixture"
USERNAME = "fixture-user"
PASSWORD = "fixture-password"
ARTICLE_POSITION = 10_001
ARTICLE_ID = "alice-wonderland-1865@example.test"
MESSAGE_ID = f"<{ARTICLE_ID}>"
FILENAME = "alice-wonderland-1865.txt"
# The opening words are from Project Gutenberg ebook 11.
CONTENTS = (
    b"Alice's Adventures in Wonderland\n"
    b"by Lewis Carroll\n\n"
    b"Alice was beginning to get very tired of sitting by her sister on the bank.\n"
)
SUBJECT = f'Lewis Carroll - Alice\'s Adventures in Wonderland "{FILENAME}" yEnc (1/1)'
POSTER = "Scout Fixture <fixture@example.test>"
POSTED_AT = datetime(2026, 12, 1, 12, tzinfo=UTC)
DATE = format_datetime(POSTED_AT)
NZB_NAMESPACE = "http://www.newzbin.com/DTD/2003/nzb"


def yenc_body() -> bytes:
    """Encode the payload with its length and CRC for SABnzbd verification."""
    lines: list[bytes] = []
    encoded = bytearray()
    for value in CONTENTS:
        shifted = (value + 42) % 256
        if len(encoded) >= 127:
            lines.append(bytes(encoded))
            encoded.clear()
        if shifted in (0, 10, 13, 61):
            encoded.append(ord("="))
            shifted = (shifted + 64) % 256
        encoded.append(shifted)
    return b"\r\n".join(
        (
            f"=ybegin line=128 size={len(CONTENTS)} name={FILENAME}".encode("ascii"),
            *lines,
            bytes(encoded),
            f"=yend size={len(CONTENTS)} crc32={zlib.crc32(CONTENTS):08x}".encode("ascii"),
        )
    )


BODY = yenc_body()
OVERVIEW_FIELDS = {
    "subject": SUBJECT,
    "from": POSTER,
    "date": DATE,
    "message-id": MESSAGE_ID,
    "references": "",
    "bytes": str(len(BODY)),
    "lines": str(len(BODY.split(b"\r\n"))),
}
OVERVIEW = "\t".join((str(ARTICLE_POSITION), *OVERVIEW_FIELDS.values())).encode("ascii")


def seed(destination: Path) -> None:
    """Write the reference payload and an NZB pointing to the fixture article."""
    destination.mkdir(parents=True, exist_ok=True)
    (destination / FILENAME).write_bytes(CONTENTS)
    nzb = ET.Element("nzb", xmlns=NZB_NAMESPACE)
    nzb_file = ET.SubElement(
        nzb, "file", poster=POSTER, date=str(int(POSTED_AT.timestamp())), subject=SUBJECT
    )
    ET.SubElement(ET.SubElement(nzb_file, "groups"), "group").text = GROUP
    ET.SubElement(
        ET.SubElement(nzb_file, "segments"), "segment", bytes=str(len(BODY)), number="1"
    ).text = ARTICLE_ID
    ET.ElementTree(nzb).write(destination / "alice-wonderland-1865.nzb", encoding="utf-8", xml_declaration=True)


def includes_article(argument: str) -> bool:
    """Check whether the requested range contains the synthetic article."""
    match = re.fullmatch(r"([0-9]+)(?:-([0-9]*))?", argument)
    if match is None:
        return False
    first, last = match.groups()
    return int(first) <= ARTICLE_POSITION <= int(last or (str(ARTICLE_POSITION) if last == "" else first))


class NewsHandler(socketserver.StreamRequestHandler):
    """Answer the NNTP commands used by nzb-scout and SABnzbd."""

    server: "NewsServer"

    def setup(self) -> None:
        """Limit wait time when a client stops sending commands."""
        super().setup()
        self.request.settimeout(30)
        self.authenticated: bool = False
        self.awaiting_password: bool = False
        self.selected_group: bool = False

    def write_line(self, line: str) -> None:
        """Write an ASCII status response in NNTP wire format."""
        self.wfile.write(line.encode("ascii") + b"\r\n")

    def write_multiline(self, header: str, body: bytes) -> None:
        """Write NNTP data with dot-stuffing and the terminating dot."""
        self.write_line(header)
        for line in body.split(b"\r\n"):
            dot = b"." if line.startswith(b".") else b""
            self.wfile.write(dot + line + b"\r\n")
        self.wfile.write(b".\r\n")

    def authenticate(self, argument: str) -> None:
        """Check the fixture-only username and password."""
        mode, _, value = argument.partition(" ")
        if mode.upper() == "USER":
            self.authenticated = False
            self.awaiting_password = value == USERNAME
            self.write_line("381 Password required" if self.awaiting_password else "481 Authentication failed")
        elif mode.upper() == "PASS":
            self.authenticated = self.awaiting_password and value == PASSWORD
            self.awaiting_password = False
            self.write_line("281 Authentication accepted" if self.authenticated else "481 Authentication failed")
        else:
            self.write_line("501 Expected AUTHINFO USER or PASS")

    def overview(self, command: str, argument: str) -> None:
        """Return overview records or individual header fields."""
        field = ""
        if command == "XHDR":
            field, _, argument = argument.partition(" ")
            field = field.lower()
            if field not in OVERVIEW_FIELDS:
                self.write_line("503 Header unavailable")
                return
        if not self.selected_group:
            self.write_line("412 No newsgroup selected")
            return
        if not includes_article(argument):
            self.write_line("423 No articles in range")
            return
        if argument == f"{ARTICLE_POSITION}-{ARTICLE_POSITION}":
            # Coverage probes a wider window. For the final archive request,
            # wait for the test to acknowledge cancellation before replying.
            deadline = monotonic() + 20
            while not self.server.resume_marker.exists():
                if monotonic() >= deadline:
                    self.write_line("400 Fixture timed out waiting for archive cancellation")
                    return
                sleep(0.05)
        if field:
            value = OVERVIEW_FIELDS[field]
            self.write_multiline("221 Header follows", f"{ARTICLE_POSITION} {value}".encode("ascii"))
        else:
            self.write_multiline("224 Overview follows", OVERVIEW)

    def article(self, command: str, argument: str) -> None:
        """Return article status, headers, or the yEnc body."""
        if argument != MESSAGE_ID and not (argument == str(ARTICLE_POSITION) and self.selected_group):
            self.write_line("430 No such article")
            return
        if command == "STAT":
            self.write_line(f"223 {ARTICLE_POSITION} {MESSAGE_ID}")
        elif command == "BODY":
            self.write_multiline(f"222 {ARTICLE_POSITION} {MESSAGE_ID}", BODY)
        else:
            fields = {**OVERVIEW_FIELDS, "newsgroups": GROUP}
            headers = "\r\n".join(
                f"{name.title()}: {value}" for name, value in fields.items() if value
            ).encode("ascii")
            if command == "HEAD":
                self.write_multiline(f"221 {ARTICLE_POSITION} {MESSAGE_ID}", headers)
            else:
                self.write_multiline(f"220 {ARTICLE_POSITION} {MESSAGE_ID}", headers + b"\r\n\r\n" + BODY)

    def handle(self) -> None:
        """Serve commands until the client leaves, times out, or disconnects."""
        try:
            self.write_line("201 Fixture ready, posting prohibited")
            for raw in self.rfile:
                command, _, argument = raw.decode("ascii", errors="replace").strip().partition(" ")
                command = command.upper()
                if command == "QUIT":
                    self.write_line("205 Closing connection")
                    return
                if command == "CAPABILITIES":
                    self.write_multiline("101 Capabilities follow", b"VERSION 2\r\nREADER\r\nOVER\r\nAUTHINFO USER")
                elif command == "MODE" and argument.upper() == "READER":
                    self.write_line("201 Fixture ready, posting prohibited")
                elif command == "AUTHINFO":
                    self.authenticate(argument)
                elif not self.authenticated:
                    self.write_line("480 Authentication required")
                elif command == "GROUP":
                    if argument == GROUP:
                        self.selected_group = True
                        self.write_line(f"211 1 1 {ARTICLE_POSITION} {GROUP}")
                    else:
                        self.write_line("411 No such newsgroup")
                elif command in ("OVER", "XOVER", "XHDR"):
                    self.overview(command, argument)
                elif command in ("STAT", "HEAD", "BODY", "ARTICLE"):
                    self.article(command, argument)
                else:
                    self.write_line("500 Command unavailable")
        except (ConnectionError, TimeoutError):
            return


class NewsServer(socketserver.ThreadingTCPServer):
    """Accept concurrent connections from the app and download client."""

    allow_reuse_address = True
    daemon_threads = True
    resume_marker: Path


def main() -> None:
    """Parse and dispatch the requested fixture operation."""
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="command", required=True)
    serve = commands.add_parser("serve", help="run the synthetic NNTP server")
    serve.add_argument("--host", default="127.0.0.1")
    serve.add_argument("--port", type=int, default=1119)
    serve.add_argument("--resume-marker", type=Path, required=True)
    seeder = commands.add_parser("seed", help="write the matching NZB and expected payload")
    seeder.add_argument("directory", type=Path)
    args = parser.parse_args()
    if args.command == "seed":
        seed(args.directory)
        return
    with NewsServer((args.host, args.port), NewsHandler) as server:
        server.resume_marker = args.resume_marker
        server.serve_forever()


if __name__ == "__main__":
    main()
