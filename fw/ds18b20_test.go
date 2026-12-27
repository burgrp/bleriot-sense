package sense

import (
	"testing"
	"time"

	"github.com/burgrp/bleriot-sense/fw/v2/spec"
	"github.com/burgrp/tinygo-drivers/onewire/ds18b20"
)

func TestDS18B20FailureThreshold(t *testing.T) {
	for _, test := range []struct {
		name       string
		configured uint8
		wantNullAt int
	}{
		{"default", 0, 10},
		{"first miss", 1, 1},
		{"maximum", 255, 255},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := newDS18B20Sampler(spec.Config{Mode: spec.ModeDS18B20, DS18B20FailureThreshold: test.configured})
			cycle := func(status ds18b20.Status, sample int16) {
				t.Helper()
				s.phase = ds18b20ReadSensors
				s.configured = 1
				s.complete(status, sample, s.nextAction, int64(time.Second))
				if s.index != 1 {
					t.Fatalf("read with status %v did not advance to the next sensor", status)
				}
				s.finish(s.nextAction, int64(time.Second))
			}

			cycle(ds18b20.StatusInvalidScratchpad, 0)
			if _, null := s.read(0); !null {
				t.Fatal("a sensor without a valid sample must report null")
			}
			cycle(ds18b20.StatusOK, -32)
			for misses := 1; misses <= test.wantNullAt+1; misses++ {
				cycle(ds18b20.StatusScratchpadCRC, 0)
				value, null := s.read(0)
				if null != (misses >= test.wantNullAt) || (!null && value != -32) {
					t.Fatalf("after %d misses: got (%d, %v), want -32 until miss %d", misses, value, null, test.wantNullAt)
				}
			}
			cycle(ds18b20.StatusOK, 320)
			if value, null := s.read(0); null || value != 320 {
				t.Fatalf("after recovery: got (%d, %v), want (320, false)", value, null)
			}
		})
	}
}

func TestDS18B20BusFaultCountsOnlyMissedSensors(t *testing.T) {
	s := newDS18B20Sampler(spec.Config{
		Mode:                    spec.ModeDS18B20,
		DS18B20Sensors:          make([]spec.DS18B20Sensor, 4),
		DS18B20FailureThreshold: 2,
	})
	s.phase, s.configured, s.ready = ds18b20ReadSensors, 0b1111, 0b1111
	s.samples[0], s.samples[1], s.samples[2], s.samples[3] = 16, 32, 48, 64
	const interval = int64(time.Second)

	s.complete(ds18b20.StatusScratchpadCRC, 0, 0, interval)
	s.complete(ds18b20.StatusOK, -8, 0, interval)
	s.complete(ds18b20.StatusNoPresence, 0, 0, interval)
	for index, want := range []int32{16, -8, 48, 64} {
		if value, null := s.read(index); null || value != want {
			t.Fatalf("after bus fault: sensor %d = (%d, %v), want (%d, false)", index, value, null, want)
		}
	}

	// Configuration alone does not produce a new sample, even for the first sensor.
	s.complete(ds18b20.StatusOK, 0, s.nextAction, interval)
	s.complete(ds18b20.StatusBusStuckLow, 0, s.nextAction, interval)
	for index := range 4 {
		if value, null := s.read(index); null != (index != 1) || (!null && value != -8) {
			t.Fatalf("after second fault: sensor %d = (%d, %v), only sensor 1 should still report -8", index, value, null)
		}
	}

	s.phase = ds18b20StartConversion
	s.complete(ds18b20.StatusParasitePower, 0, s.nextAction, interval)
	if _, null := s.read(1); !null {
		t.Fatal("a failed broadcast power check must count as a missed sample")
	}
}

func TestDS18B20FailedConfigurationCountsOnce(t *testing.T) {
	s := newDS18B20Sampler(spec.Config{
		Mode:                    spec.ModeDS18B20,
		DS18B20Sensors:          make([]spec.DS18B20Sensor, 2),
		DS18B20FailureThreshold: 2,
	})
	s.ready, s.samples[0] = 1, 160
	const interval = int64(time.Second)
	s.complete(ds18b20.StatusInvalidScratchpad, 0, 0, interval)
	s.complete(ds18b20.StatusOK, 0, 0, interval)
	s.phase, s.index = ds18b20StartConversion, 0
	s.complete(ds18b20.StatusOK, 0, interval, interval)
	if s.nextAction != interval+int64(ds18b20.ConversionWait12Bit) {
		t.Fatal("jitter must not change the conversion wait")
	}
	s.phase = ds18b20ReadSensors
	s.complete(ds18b20.StatusNotConfigured, 0, s.nextAction, interval)
	s.complete(ds18b20.StatusOK, 240, s.nextAction, interval)
	s.finish(s.nextAction, interval)
	if value, null := s.read(0); null || value != 160 {
		t.Fatal("a failed configuration and the skipped read must count as a single miss")
	}
	if value, null := s.read(1); null || value != 240 {
		t.Fatal("the healthy sensor must still get a fresh sample")
	}
	if delay := time.Duration(s.nextAction - 2*interval); delay < 0 || delay >= 10*time.Millisecond {
		t.Fatalf("unexpected delay before next scan: %v", delay)
	}
	s.complete(ds18b20.StatusConfiguration, 0, s.nextAction, interval)
	s.complete(ds18b20.StatusConfiguration, 0, s.nextAction, interval)
	s.finish(s.nextAction, interval)
	if _, null := s.read(0); !null {
		t.Fatal("a cycle without any configured sensors must count as a miss")
	}
}
