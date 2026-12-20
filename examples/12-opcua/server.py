"""A small OPC UA server to try the example against.

    pip install asyncua
    python3 server.py

It serves one writable variable and changes it every two seconds, and
prints the node id to put into values/values.yaml.
"""
import asyncio
import random

from asyncua import Server


async def main():
    server = Server()
    await server.init()
    server.set_endpoint("opc.tcp://127.0.0.1:4840/example/")
    index = await server.register_namespace("http://example.test/press")
    press = await server.nodes.objects.add_object(index, "Press")
    temperature = await press.add_variable(index, "Temperature", 21.5)
    setpoint = await press.add_variable(index, "Setpoint", 20.0)
    await setpoint.set_writable()
    print("temperature node:", temperature.nodeid.to_string(), flush=True)
    print("setpoint node:   ", setpoint.nodeid.to_string(), flush=True)
    async with server:
        while True:
            await asyncio.sleep(2)
            await temperature.write_value(round(21 + random.random() * 2, 2))


asyncio.run(main())
