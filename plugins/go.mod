module github.com/parthakonda/k8s-iot-helm/plugins

go 1.23.0

require (
	github.com/coder/websocket v1.8.13
	github.com/eclipse/paho.mqtt.golang v1.5.0
	github.com/gopcua/opcua v0.8.0
	github.com/gosnmp/gosnmp v1.40.0
	github.com/mochi-mqtt/server/v2 v2.7.9
	github.com/parthakonda/k8s-iot-helm/sdk/go v0.0.0
	github.com/plgd-dev/go-coap/v3 v3.3.6
	github.com/twmb/franz-go v1.18.1
	github.com/twmb/franz-go/pkg/kfake v0.0.0-20250121001354-6ea03e3a3810
)

require (
	github.com/dsnet/golib/memfile v1.0.0 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/gorilla/websocket v1.5.3 // indirect
	github.com/klauspost/compress v1.17.11 // indirect
	github.com/pierrec/lz4/v4 v4.1.22 // indirect
	github.com/pion/dtls/v3 v3.0.2 // indirect
	github.com/pion/logging v0.2.2 // indirect
	github.com/pion/transport/v3 v3.0.7 // indirect
	github.com/rs/xid v1.4.0 // indirect
	github.com/twmb/franz-go/pkg/kmsg v1.9.0 // indirect
	go.uber.org/atomic v1.11.0 // indirect
	golang.org/x/crypto v0.32.0 // indirect
	golang.org/x/exp v0.0.0-20241204233417-43b7b7cde48d // indirect
	golang.org/x/net v0.33.0 // indirect
	golang.org/x/sync v0.10.0 // indirect
	golang.org/x/sys v0.29.0 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
)

replace github.com/parthakonda/k8s-iot-helm/sdk/go => ../sdk/go
