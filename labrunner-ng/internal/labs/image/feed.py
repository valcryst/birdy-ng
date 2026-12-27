#!/usr/bin/env python3
"""Replays recorded BGP messages to the local BIRD.

BIRD connects, so a restarted or reset session gets the whole table again. The
hold time is 0 on both sides, which leaves nothing to answer while sending.
"""
import gzip
import socket
import struct
import sys

LISTEN = ("127.0.0.2", 1790)
MARKER = b"\xff" * 16
OPEN, KEEPALIVE = 1, 4


def message(kind, body=b""):
    return MARKER + struct.pack("!HB", 19 + len(body), kind) + body


def capability(code, value):
    return bytes([2, len(value) + 2, code, len(value)]) + value


def open_message(asn):
    options = (
        capability(1, struct.pack("!HBB", 1, 0, 1))
        + capability(1, struct.pack("!HBB", 2, 0, 1))
        + capability(65, struct.pack("!I", asn))
    )
    short = asn if asn < 65536 else 23456
    return message(OPEN, struct.pack("!BHH4sB", 4, short, 0, socket.inet_aton(LISTEN[0]), len(options)) + options)


def serve(conn, asn, path):
    conn.sendall(open_message(asn) + message(KEEPALIVE))
    # Updates are only valid once BIRD has confirmed the session.
    seen, data = set(), b""
    while KEEPALIVE not in seen:
        chunk = conn.recv(4096)
        if not chunk:
            return
        data += chunk
        while len(data) >= 19 and len(data) >= (size := struct.unpack("!H", data[16:18])[0]):
            seen.add(data[18])
            data = data[size:]
    with gzip.open(path) as feed:
        while chunk := feed.read(1 << 16):
            conn.sendall(chunk)
    print("feed: all routes sent", flush=True)
    while conn.recv(4096):
        pass


def main():
    asn, path = int(sys.argv[1]), sys.argv[2]
    with socket.create_server(LISTEN) as server:
        while True:
            conn, _ = server.accept()
            with conn:
                try:
                    serve(conn, asn, path)
                except OSError as error:
                    print(f"feed: {error}", flush=True)


if __name__ == "__main__":
    main()
