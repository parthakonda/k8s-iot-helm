"""A small WebSocket device to try the example against.

    pip install websockets
    python3 server.py

It answers {"ask": "..."} with a reading, and pushes an event every three
seconds to everyone connected.
"""
import asyncio
import json
import random

import websockets

clients = set()


async def serve(socket):
    clients.add(socket)
    try:
        async for raw in socket:
            try:
                question = json.loads(raw).get("ask")
            except (ValueError, AttributeError):
                question = None
            if question == "temperature":
                await socket.send(json.dumps({"temperature": 21.5, "unit": "C"}))
            elif question == "version":
                await socket.send(json.dumps({"version": "3.2.0"}))
            else:
                await socket.send(json.dumps({"error": "unknown question"}))
    finally:
        clients.discard(socket)


async def push():
    while True:
        await asyncio.sleep(3)
        event = json.dumps({"event": "motion", "zone": random.choice(["door", "hall", "dock"])})
        for socket in list(clients):
            try:
                await socket.send(event)
            except websockets.ConnectionClosed:
                pass


async def main():
    async with websockets.serve(serve, "127.0.0.1", 8765):
        print("listening on ws://127.0.0.1:8765", flush=True)
        await push()


asyncio.run(main())
