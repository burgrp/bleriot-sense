# BleRiot Sense firmware

This module is the importable BleRiot Sense firmware and local inventory for the
`PY32F003L16S6TU` hardware in `board`.

External hubs import the versioned device specification as:

```go
import sense "github.com/burgrp/bleriot-sense/fw/v2/spec"
```

- MCU: `PY32F003L16S6TU` (32 KiB flash, 4 KiB RAM).
- TinyGo and pyOCD target: `py32f003x6`.
- Sensor input: `PA0`.
- PAN2110 SCK: `PA1`.
- PAN2110 DATA: `PA2`.
- PAN2110 CSN: `PB0`.

## Sensor mode

Set `senseConfig` in `cmd/dev/main.go` to match the assembled input network.
Build the device type from the same value so its register table matches the
baked firmware configuration:

```go
var senseConfig = spec.Config{
	Mode:                       spec.ModeNTC,
	SampleIntervalMilliseconds: 1000,
	ADCSamples:                 16,
}

Type:   spec.TypeForConfig(senseConfig, spec.Calibration{}),
Config: senseConfig,
```

Supported values are:

| Mode | Assembly population | Registry values |
|---|---|---|
| `spec.ModeNTC` | AR1 10 kΩ, AR2 4.02 kΩ, AR3 DNP, AC1 100 nF | `temperature` in °C |
| `spec.ModeFlow` | Driven: AR1 DNP, AR2 4.02 kΩ, AR3 6.49 kΩ, AC1 DNP; open collector: AR1 10 kΩ, AR2 4.02 kΩ, AR3/AC1 DNP | `flow` in L/min with calibration, otherwise `frequency` in Hz; cumulative `pulses` in either case |
| `spec.ModePressure` | AR1 DNP, AR2 4.02 kΩ, AR3 6.49 kΩ, AC1 100 nF | `pressure` in Pa with calibration; otherwise sensor-output `voltage` in V |
| `spec.ModeDS18B20` | AR1 4.7 kΩ, AR2 100 Ω, AR3/AC1 DNP | `temperature` in °C |

The mode is inventory-as-code and is baked into the image by `node build`. It
does not electronically change the assembly population at runtime. Rebuild and
flash the node after changing it.

NTC and pressure calculations run in the hub; the node transmits averaged raw
12-bit ADC codes. Flow frequency is transmitted in millihertz and converted to
hertz by the hub, or to L/min when host-only flow calibration is supplied.

### ZJ-B10 flow

The connected sensor is labeled ZJ-B10. The local inventory selects flow mode
and provisionally retains the earlier YF-B10 relationship
`frequencyHz = 6 * flowLitresPerMinute - 8`; calibration against the actual
sensor is deferred:

```go
var senseConfig = spec.Config{
	Mode:                       spec.ModeFlow,
	SampleIntervalMilliseconds: 1000,
}

var senseCalibration = spec.Calibration{
	Flow: &spec.FlowCalibration{
		HzPerLitrePerMinute: 6,
		OffsetHz:           -8,
	},
}
```

The hub publishes `sense.flow` in L/min as `(frequencyHz + 8) / 6`.
Zero pulses in a sample interval explicitly means zero flow, not 1.333 L/min.
`sense.pulses` remains the cumulative raw pulse count since node boot; it is not
litres. This offset formula does not imply a constant pulses-per-litre factor.
Omitting flow calibration preserves `sense.frequency` in Hz. Calibration
requires flow mode, a finite positive slope, and a finite frequency offset.

This formula is a selected seller specification, not a universal YF-B10
constant. [EcoRobotics](https://www.ecorobotics.com.na/products/brass-water-flow-sensor-g1-yf-b10)
lists `6Q - 8` over 2–50 L/min, while
[SmartHomeShop](https://smarthomeshop.io/en/products/water-flow-sensor-yf-b10-g1-dn25)
lists approximately `7.5Q - 3`. Verify the actual sensor by measuring a known
water volume; readings below the specified minimum flow are not calibrated.

The existing firmware counts rising edges on PA0 using EXTI, without an internal
pull-up. It works with either correctly populated external input circuit, but
cannot detect the sensor's output topology. Remove `AC1` for either flow
population. Follow [the electrical checks](../ANALOG-INPUT.md#identifying-an-unknown-yf-b10-output)
before deciding whether to fit `AR1` or remove `AR3`.

The connected ZJ-B10 has been checked with an oscilloscope: the external `AR1`
pull-up produces clean 3.3 V pulses. Use the open-collector population for this
sensor; no internal MCU pull-up is needed. This confirms the electrical
interface, not the flow calibration.

Switching from pressure to flow requires rebuilding and flashing the node, then
restarting the hub. Changing only host flow calibration requires only a hub
restart.

### Pressure calibration

Pressure calibration is host-only. For a sensor with 0.5–4.5 V output covering
0–500,000 Pa (0–5 bar), configure:

```go
var senseCalibration = spec.Calibration{
	Pressure: &spec.PressureCalibration{
		ZeroVoltage:      0.5,
		FullScaleVoltage: 4.5,
		FullScalePa:      500_000,
	},
}
```

With this calibration, tag 1 is published as `sense.pressure` in Pa rather
than `sense.voltage`. The hub first reconstructs the sensor voltage through
the board divider, then applies
`pressure = (voltage - ZeroVoltage) * FullScalePa / (FullScaleVoltage - ZeroVoltage)`.
Values are not clamped, so small negative zero-pressure errors remain visible.
Omitting pressure calibration preserves the voltage register. Calibration values
must be finite, with `0 <= ZeroVoltage < FullScaleVoltage` and positive
`FullScalePa`. Calibration requires pressure mode.

Restart the hub after changing calibration; no node rebuild or reflash is needed
if the node is already running pressure mode. The previous pressure calibration
is retained as a comment in the local inventory, including its measured
zero-pressure voltage of 0.473 V.

### DS18B20

DS18B20 mode supports up to 20 externally powered devices. Connect all sensors
in parallel: J2 pin 1 to GND, pin 2 to DQ, and pin 3 to VDD. DQ is pulled up to
3.3 V; do not connect a 5 V DQ pull-up. Parasite power is not supported.

At every boot, firmware enumerates the bus and prints copy-pasteable IDs over
RTT before starting the radio:

```text
DS18B20 ID: [8]byte{40, 255, 100, 30, 147, 22, 4, 128}
```

One temperature register needs no configured ID. It binds automatically only
when exactly one DS18B20 is discovered. For multiple registers, configure every
ID in register order:

```go
var senseConfig = spec.Config{
	Mode:                       spec.ModeDS18B20,
	SampleIntervalMilliseconds: 1000,
	DS18B20FailureThreshold:    10,
	DS18B20Sensors: []spec.DS18B20Sensor{
		{ID: [8]byte{40, 255, 100, 30, 147, 22, 4, 128}},
		{ID: [8]byte{40, 2, 2, 3, 4, 5, 6, 199}},
	},
}
```

Optional per-register calibration is supplied only when constructing the host
device type. It is not part of `spec.Config`, is not baked into firmware, and
does not alter the signed Q12.4 value returned by the node:

```go
var senseCalibration = spec.Calibration{
	DS18B20: map[int]float64{
		3: 1,
	},
}

Type:   spec.TypeForConfig(senseConfig, senseCalibration),
Config: senseConfig,
```

The hub publishes $raw/16 + OffsetCelsius$. Supply either no calibration entries
or sparse offsets keyed by one-based DS18B20 sensor index, matching register names
such as `temperature.3`. Indexes must identify configured registers, offsets must
be finite, and nonzero offsets are included in Registry metadata as
`offsetCelsius`.

DS18B20 registers use the dedicated contiguous tag range 256–275. A one-register
inventory uses `temperature`; a multidrop inventory uses `temperature.1` through
`temperature.20`. Generic sample tag 1 and flow pulse-count tag 2 remain separate.
Per-instance `RegistryNames` may assign meaningful deployment names without
changing these wire identities.

The node validates ROM and scratchpad CRCs and transmits signed Q12.4 values.
It broadcasts one conversion, waits 800 ms while polling the radio, then reads
one addressed sensor per main-loop pass. One 12-bit addressed read takes about
11.7 ms; `bleNode.Poll()` runs between reads, so 20 sensors do not create one
continuous roughly 234 ms radio blackout. With 20 sensors, the
800 ms conversion and addressed reads take about 1.04 s for a nominal 1 s cycle.

The node tries to read each sensor once per cycle. If a read fails, the node
continues with the next sensor. It tries the failed sensor again after a new
conversion in the next cycle. To avoid periodic interference, the node adds a
random delay of less than 10 ms before the next cycle.

`DS18B20FailureThreshold` sets the number of consecutive missed samples that
causes a register to report null. Omit the field or set it to `0` to use the
default of **10**. Set it to `1` to report null on the first miss. The maximum
is `255`. This setting applies only to DS18B20 mode.

Each sensor has a separate counter. Before the first valid sample, GET returns
null. With the default setting, GET returns the last valid value for misses
1 through 9 and null from miss 10. A valid sample immediately updates the
value and resets the counter. GET does not change the counter or indicate
whether the value is new.

A failed configuration and the skipped read count as one miss. If a bus
fault stops a scan, only sensors without a result for that cycle get a miss.
The node does not count a failed read twice.

The protocol implementation comes from `github.com/burgrp/tinygo-drivers/onewire`.
This board supplies only the PA0 open-drain, TIM3 1 MHz counter, and interrupt
adapter in `onewire_py32.go`.

The node retains the latest full-resolution sample for scheduled GET responses.
In flow mode, the pulse interrupt only increments an in-memory counter; each
sample interval updates both the frequency and cumulative `pulses` register.

NTC and pressure modes reply with protocol NULL for averaged ADC codes at or
below 64 or at or above 4031. An open NTC is pulled high; an open pressure input
is pulled low. The pressure sensor's documented 0.5–5.25 V range remains inside
these thresholds. Hub-side NTC checks remain as a defensive fallback.

Flow is the hardware exception: no pulses is electrically identical to an
unplugged sensor, so firmware preserves a valid `0 Hz` reading. True flow-sensor
presence detection requires an additional hardware signal or heartbeat.

## Build and run

From this directory:

```sh
go test ./...
go run ./cmd/dev node gen --name sense
go run ./cmd/dev node build --name sense --disassembly
go run ./cmd/dev node build --name sense --flash --rtt
```

Run the hub against a Registry server with:

```sh
go run ./cmd/dev hub --registry http://localhost:8080 --diagnostics rf
```

The build command creates a private module under `.bleriot/firmware/sense`,
generates the node entry point, and calls `sense.Run` with the RF identity and
baked `spec.Config`.

The upstream TinyGo `py32f003x6` target reserves a 1 KiB system stack. Firmware
uses `--scheduler none`; sensor acquisition shares the nonblocking node loop so
no heap-backed goroutine stacks are required.

## First boot

On the eight-pin package, the PAN2110 CSN pad is shared with `PF2-NRST`. On first
boot the firmware preserves all option bytes except `NRST_MODE`, changes that
one option to GPIO, and requests one option-byte reload reset. Later boots do
not write the option bytes. SWD remains available on the separate SWDIO and
SWCLK pads.