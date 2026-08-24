#!/usr/bin/env python3
"""通用 TCP 字节转发隧道（天然支持 HTTP/WebSocket 等任意协议）。

用法:
  python3 tunnel.py --listen 127.0.0.1:18000 --target 172.22.16.1:18010
  python3 tunnel.py -L 0.0.0.0:18010 -T 127.0.0.1:18000
"""
import argparse
import asyncio
import sys


async def pipe(reader, writer):
    try:
        while True:
            data = await reader.read(65536)
            if not data:
                break
            writer.write(data)
            await writer.drain()
    except Exception:
        pass
    finally:
        try:
            writer.close()
        except Exception:
            pass


async def handle(reader, writer, target_host, target_port):
    try:
        treader, twriter = await asyncio.open_connection(target_host, target_port)
    except Exception as exc:
        print(f"[tunnel] target connect {target_host}:{target_port} failed: {exc}", flush=True)
        writer.close()
        return
    try:
        await asyncio.gather(pipe(reader, twriter), pipe(treader, writer))
    except Exception:
        pass
    try:
        writer.close()
    except Exception:
        pass


def parse_addr(s):
    host, _, port = s.rpartition(":")
    return host, int(port)


async def main():
    ap = argparse.ArgumentParser(description="TCP 双向隧道")
    ap.add_argument("--listen", "-L", required=True, help="本地监听地址 host:port")
    ap.add_argument("--target", "-T", required=True, help="转发目标地址 host:port")
    args = ap.parse_args()
    lhost, lport = parse_addr(args.listen)
    thost, tport = parse_addr(args.target)
    server = await asyncio.start_server(
        lambda r, w: handle(r, w, thost, tport), lhost, lport, reuse_address=True
    )
    print(f"[tunnel] {args.listen} -> {args.target}", flush=True)
    async with server:
        await server.serve_forever()


if __name__ == "__main__":
    try:
        asyncio.run(main())
    except KeyboardInterrupt:
        sys.exit(0)
