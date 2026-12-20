# Go SDK

Write drivers and simulators for the IoT agent. No dependencies beyond the
standard library.

```go
import iotsdk "github.com/parthakonda/k8s-iot-helm/sdk/go"
```

The quickest start is `iot_engine new driver <name>`, which writes a
working driver you can build and install at once. The guide is
[docs/sdk.md](../../docs/sdk.md); the wire format is
[PROTOCOL.md](../PROTOCOL.md).

| File | |
|---|---|
| `driver.go` | `Driver`, `Conn`, `Subscriber`, `Serve`, the error helpers |
| `simulator.go` | `ServeSimulator` |
| `options.go` | `Read`: typed settings from options or a spec |
| `wire.go` | the messages exchanged with the agent |
