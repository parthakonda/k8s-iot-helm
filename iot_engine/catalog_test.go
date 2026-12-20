package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/creack/pty"

	"iot_engine/platform"
	"iot_engine/simulators"
)

// The device packages in ../catalog are what the store offers. Each must
// load as it is, with the simulator it brings.
func catalogDir(t *testing.T) string {
	t.Helper()
	if _, err := os.Stat("../catalog/devices"); err != nil {
		t.Skip("the catalog folder is not next to iot_engine")
	}
	return "../catalog/devices"
}

func TestCatalogDevicePackagesLoad(t *testing.T) {
	root := catalogDir(t)
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		t.Run(entry.Name(), func(t *testing.T) {
			runExample(t, platform.Options{Single: singleDirs(filepath.Join(root, entry.Name()))}, nil)
		})
	}
}

// The MET ONE 6000 package against the simulator it brings. The calls run
// in order: later ones see what earlier ones wrote.
func TestCatalogMetOne6000(t *testing.T) {
	pkg := filepath.Join(catalogDir(t), "metone-6000")
	runExample(t, platform.Options{Single: singleDirs(pkg)}, []exampleCall{
		// Reading: text, packed dates, versions.
		{"GET", "/metone/identity", "", "", 200, `{"calibrationDue":"2027-03-14","firmwareVersion":"1.05","hardwareVersion":"1.00","lastCalibration":"2026-03-14","manufacturer":"HACH ULTRA ANALYTICS","model":"MET ONE 6015","sensorId":"8801","serialNumber":"SIM0001234"}`},
		{"GET", "/metone/configuration", "", "", 200, `"clock":"2026-12-20T09:30:00Z"`},
		{"GET", "/metone/configuration", "", "", 200, `"countMode":"cumulative","delayPeriod":"00:00:10","flowUnits":"cfm","holdPeriod":"00:00:00","location":"Filling line 2","protocol":"Modbus","sampleControl":"stop","sampleCycles":0,"sampleMode":"auto","samplePeriod":"00:01:00","slaveAddress":1`},
		{"GET", "/metone/sample", "", "", 200, `{"alarms":[],"calibrationMillivolts":1250,"counts":{"channel1":3520,"channel2":1210,"channel3":29,"channel4":4},"flowCfm":1,"location":"Filling line 2","relativeHumidityPercent":45.2,"samplePeriod":"00:01:00","sampleVolumeRaw":2830,"sampledAt":"2026-12-20T09:29:00Z","slaveAddress":1,"statusRegister":0,"temperatureCelsius":21.5}`},
		{"GET", "/metone/metone-01/sample", "", "", 200, `"channel1":3520`},
		{"GET", "/metone/metone-99/sample", "", "", 404, `has no device named \"metone-99\"`},
		{"GET", "/metone/channels", "", "", 200, `{"alarmLimit":100000,"channel":1,"inUse":true,"sizeLabel":{"asFloat":0.5,`},
		{"GET", "/metone/diagnostics", "", "", 200, `{"analog5VoltMillivolts":4998,"errorRegister":0,"healthy":true,"laserCalibrationMillivolts":1250,"laserCurrentMilliamps":62,"supply3V3Millivolts":3305,"supply5VoltMillivolts":5012}`},

		// Starting and stopping.
		{"GET", "/metone/status", "", "", 200, `{"bufferedRecords":2,"sampling":false,"state":"stop"}`},
		{"POST", "/metone/start", "", "", 200, `"output":"started","steps":[{"name":"Sample control - run","kind":"WriteRegister","output":1}]`},
		{"GET", "/metone/status", "", "", 200, `"sampling":true,"state":"count"`},
		{"GET", "/metone/configuration", "", "", 200, `"sampleControl":"run"`},
		{"POST", "/metone/stop", "", "", 200, `"output":"stopped"`},
		{"GET", "/metone/status", "", "", 200, `"sampling":false,"state":"stop"`},

		// Settings: only what is named is written.
		{"POST", "/metone/sampling", "", `{"mode":"manual","cycles":5,"samplePeriod":"00:02:30","holdPeriod":"01:00:05","countMode":"differential"}`, 200, `"written":["mode","cycles","samplePeriod","holdPeriod","countMode"]`},
		{"GET", "/metone/configuration", "", "", 200, `"countMode":"differential","delayPeriod":"00:00:10","flowUnits":"cfm","holdPeriod":"01:00:05"`},
		{"GET", "/metone/configuration", "", "", 200, `"sampleCycles":5,"sampleMode":"manual","samplePeriod":"00:02:30"`},
		{"GET", "/metone/registers?address=106&count=4", "", "", 200, `"output":[0,542,1,5]`},
		{"POST", "/metone/sampling", "", `{}`, 400, "give at least one of"},
		{"POST", "/metone/sampling", "", `{"samplePeriod":"25:00:00"}`, 400, "data.samplePeriod: Does not match pattern"},
		{"POST", "/metone/sampling", "", `{"cycles":101}`, 400, "data.cycles: Must be less than or equal to 100"},
		{"POST", "/metone/location", "", `{"name":"Raum Ü 7"}`, 200, `"output":"Raum Ü 7"`},
		{"GET", "/metone/configuration", "", "", 200, `"location":"Raum Ü 7"`},
		{"GET", "/metone/registers?address=127&count=16", "", "", 200, `"output":[82,97,117,109,32,220,32,55,0,0,0,0,0,0,0,0]`},
		{"POST", "/metone/location", "", `{"name":"A name that is far too long"}`, 400, "data.name: String length must be less than or equal to 16"},
		{"POST", "/metone/clock", "", `{"time":"2027-01-02T03:04:05+01:00"}`, 200, `"output":"2027-01-02T02:04:05Z"`},
		{"GET", "/metone/configuration", "", "", 200, `"clock":"2027-01-02T02:04:05Z"`},
		{"POST", "/metone/clock", "", `{"time":"tomorrow"}`, 400, "data.time"},
		{"POST", "/metone/channels/3/alarm-limit", "", `{"count":250000}`, 200, `{"alarmLimit":250000,"channel":3}`},
		{"GET", "/metone/registers?address=621&count=2", "", "", 200, `"output":[3,53392]`},
		{"GET", "/metone/channels", "", "", 200, `{"alarmLimit":250000,"channel":3,`},
		{"POST", "/metone/channels/5/alarm-limit", "", `{"count":1}`, 400, "params.channel: Must be less than or equal to 4"},
		{"POST", "/metone/save", "", "", 200, `"output":"saved"`},
		{"GET", "/metone/registers?address=1103", "", "", 200, `"output":[1]`},

		// Buffered records: 32-bit counts, alarm bits, a negative temperature.
		{"POST", "/metone/records/next", "", "", 200, `{"buffered":2,"ready":true,"record":{"alarms":["flow","count","channel1Count"],"calibrationMillivolts":1248,"counts":{"channel1":125000,"channel2":8400,"channel3":310,"channel4":12},"flowCfm":0.87,"location":"Filling line 2","relativeHumidityPercent":44.8,"samplePeriod":"00:01:00","sampleVolumeRaw":2830,"sampledAt":"2026-12-20T08:15:30Z","slaveAddress":1,"statusRegister":322,"temperatureCelsius":-5}}`},
		{"POST", "/metone/records/erase", "", "", 200, `"output":"erased"`},
		{"POST", "/metone/records/next", "", "", 200, `{"buffered":0,"ready":false}`},

		// Raw access.
		{"GET", "/metone/registers?address=15&count=10&type=string", "", "", 200, `"output":"MET ONE 6015"`},
		{"POST", "/metone/registers", "", `{"address":149,"value":1}`, 200, `"output":1`},
		{"GET", "/metone/registers?address=149", "", "", 200, `"output":[1]`},
		{"GET", "/metone/registers", "", "", 400, "address"},
	})
}

// The same package set up the other way round: a counter that answers from
// the input-register table, sends the low half of 32-bit values first and
// speaks RTU framing. Only the values file differs.
func TestCatalogMetOne6000OtherSettings(t *testing.T) {
	pkg := filepath.Join(catalogDir(t), "metone-6000")
	site := t.TempDir()
	for _, part := range []string{"devices", "workloads", "services"} {
		if err := os.CopyFS(filepath.Join(site, part), os.DirFS(filepath.Join(pkg, part))); err != nil {
			t.Fatal(err)
		}
	}
	writeTree(t, site, map[string]string{
		"values/metone.yaml": `
metoneReadWith: input
metoneWordOrder: CDAB
metoneTransport: rtu-over-tcp
metoneSlaveId: 17
`,
		"simulators/metone.yaml": `
apiVersion: iot.phz/v1
kind: Simulator
metadata: {name: metone-sim}
spec:
  protocol: modbus
  config:
    transport: rtu-over-tcp
    inputRegisters:
      - {address: 38, values: [3, 100]}                 # an old firmware: revision C
      - {address: 300, values: [2026, 3086, 23, 15163]} # 14 December, 23:59:59
      - {address: 309, value: 2048}                     # bit 11: channel 4 count alarm
      - {address: 311, values: [34464, 1]}              # 100000, low half first
      - {address: 317, values: [65535, 65535]}          # the largest count
      - {address: 344, value: 250}
      - {address: 400, value: 1}
      - {address: 402, value: 1}
      - {address: 509, values: [0, 2]}                  # the status in the second register
      - {address: 511, values: [7, 0]}
      - {address: 1200, value: 4}
`,
	})
	runExample(t, platform.Options{Single: singleDirs(site)}, []exampleCall{
		{"GET", "/metone/identity", "", "", 200, `"firmwareVersion":"revision C","hardwareVersion":"1.00"`},
		{"GET", "/metone/sample", "", "", 200, `"alarms":["channel4Count"]`},
		{"GET", "/metone/sample", "", "", 200, `"counts":{"channel1":100000,"channel2":0,"channel3":0,"channel4":4294967295}`},
		{"GET", "/metone/sample", "", "", 200, `"sampledAt":"2026-12-14T23:59:59Z"`},
		{"GET", "/metone/status", "", "", 200, `{"bufferedRecords":1,"sampling":true,"state":"hold"}`},
		{"POST", "/metone/records/next", "", "", 200, `"alarms":["flow"]`},
		{"POST", "/metone/records/next", "", "", 200, `"counts":{"channel1":7,`},
		// Writes go to holding registers, low half first.
		{"POST", "/metone/channels/1/alarm-limit", "", `{"count":100000}`, 200, `"alarmLimit":100000`},
		{"GET", "/metone/registers?address=617&count=2&table=holding", "", "", 200, `"output":[34464,1]`},
		{"GET", "/metone/registers?address=311&count=2", "", "", 200, `"output":[34464,1]`},
	})
}

// An RS-485 counter: Modbus RTU on a serial port, with a pseudo-terminal as
// the cable. Naming a real address also switches the package's simulator off.
func TestCatalogMetOne6000OnASerialLine(t *testing.T) {
	pkg := filepath.Join(catalogDir(t), "metone-6000")
	counterEnd, agentEnd, err := pty.Open()
	if err != nil {
		t.Skipf("no pseudo-terminal available: %v", err)
	}
	defer counterEnd.Close()
	defer agentEnd.Close()
	counter := simulators.NewModbusRTU(counterEnd)
	counter.SetHolding(1200, 3)
	counter.SetHolding(400, 7)
	counter.SetHolding(104, 1)

	site := t.TempDir()
	for _, part := range []string{"devices", "workloads", "services", "simulators"} {
		if err := os.CopyFS(filepath.Join(site, part), os.DirFS(filepath.Join(pkg, part))); err != nil {
			t.Fatal(err)
		}
	}
	writeTree(t, site, map[string]string{"values/metone.yaml": `
metoneAddress: ` + agentEnd.Name() + `
metoneTransport: rtu
metoneSlaveId: 3
metoneBaudRate: 9600
metoneParity: N
metoneTimeout: 2s
`})
	runExample(t, platform.Options{Single: singleDirs(site)}, []exampleCall{
		{"GET", "/metone/status", "", "", 200, `{"bufferedRecords":7,"sampling":true,"state":"count"}`},
		{"POST", "/metone/stop", "", "", 200, `"output":"stopped"`},
		{"POST", "/metone/sampling", "", `{"samplePeriod":"00:10:00"}`, 200, `"written":["samplePeriod"]`},
		{"GET", "/-/status", adminToken, "", 200, `"name":"metone-sim","protocol":"modbus","running":false`},
	})
	if counter.Holding(104) != 2 {
		t.Errorf("sample control register = %d, want 2 (stop)", counter.Holding(104))
	}
	if counter.Holding(106) != 0 || counter.Holding(107) != 10*256 {
		t.Errorf("sample period registers = %d, %d; want 0, 2560", counter.Holding(106), counter.Holding(107))
	}
}
