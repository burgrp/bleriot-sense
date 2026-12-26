package sense

import (
	"testing"
	"time"

	"github.com/burgrp/tinygo-drivers/onewire/ds18b20"
)

func TestDS18B20ReadRetriesPerSensor(t *testing.T) {
	s := ds18b20Sampler{phase: ds18b20ReadSensors, configured: 0b11, ready: 0b11}
	s.samples[0], s.samples[1] = 160, 320
	now := int64(time.Second)

	for index, lastStatus := range []ds18b20.Status{ds18b20.StatusOK, ds18b20.StatusScratchpadCRC} {
		previous := s.samples[index]
		for _, status := range []ds18b20.Status{ds18b20.StatusScratchpadCRC, ds18b20.StatusInvalidScratchpad} {
			s.complete(status, 0, now, int64(time.Second))
			if s.phase != ds18b20ReadSensors || int(s.index) != index || s.configured != 0b11 {
				t.Fatalf("sensor %d: %v did not keep the same scratchpad read pending", index, status)
			}
			if delay := time.Duration(s.nextAction - now); delay != 10*time.Millisecond {
				t.Fatalf("retry delay = %v, want 10 ms", delay)
			}
			if value, null := s.read(index); null || value != previous {
				t.Fatalf("sensor %d during retry = (%d, %v), want (%d, false)", index, value, null, previous)
			}
			now = s.nextAction + int64(12*time.Millisecond)
		}
		s.complete(lastStatus, -32, now, int64(time.Second))
	}

	if value, null := s.read(0); null || value != -32 {
		t.Fatalf("recovered sensor = (%d, %v), want (-32, false)", value, null)
	}
	if _, null := s.read(1); !null || s.configured != 0b01 || s.index != 2 {
		t.Fatal("three failed reads must invalidate only the failed sensor and advance")
	}
}

func TestDS18B20BusFaultExhaustion(t *testing.T) {
	s := ds18b20Sampler{
		phase: ds18b20ReadSensors, index: 1, configured: 0b11, ready: 0b11,
		conversionStarted: int64(time.Second),
	}
	now := int64(1850 * time.Millisecond)
	for _, status := range []ds18b20.Status{ds18b20.StatusNoPresence, ds18b20.StatusBusStuckLow} {
		s.complete(status, 0, now, int64(time.Second))
		if s.ready != 0b11 || s.configured != 0b11 || s.index != 1 || s.phase != ds18b20ReadSensors {
			t.Fatalf("%v invalidated the bus before the last attempt", status)
		}
		now = s.nextAction
	}
	s.complete(ds18b20.StatusNoPresence, 0, now, int64(time.Second))
	if s.ready != 0 || s.configured != 0 || s.phase != ds18b20Configure || s.index != 0 {
		t.Fatal("persistent bus fault must invalidate all sensors and restart configuration")
	}
	if s.nextAction != int64(2*time.Second) {
		t.Fatalf("next cycle starts at %v, want 2s", time.Duration(s.nextAction))
	}

	now = s.nextAction
	s.complete(ds18b20.StatusBusStuckLow, 0, now, int64(time.Second))
	if s.nextAction != now+int64(10*time.Millisecond) || s.index != 0 {
		t.Fatal("configuration must get a new retry budget in the next cycle")
	}
	s.complete(ds18b20.StatusOK, 0, s.nextAction, int64(time.Second))
	if _, null := s.read(0); !null || s.configured != 1 || s.index != 1 {
		t.Fatal("successful configuration must not publish a stale sample")
	}
}

func TestDS18B20ConversionRetry(t *testing.T) {
	s := ds18b20Sampler{phase: ds18b20StartConversion, configured: 1, ready: 1}
	now := int64(time.Second)
	s.complete(ds18b20.StatusNoPresence, 0, now, int64(time.Second))
	if s.phase != ds18b20StartConversion || s.ready != 1 || s.nextAction != now+int64(10*time.Millisecond) {
		t.Fatal("missing presence must defer the conversion without clearing the last reading")
	}
	now = s.nextAction
	s.complete(ds18b20.StatusOK, 0, now, int64(time.Second))
	if s.phase != ds18b20WaitConversion || s.nextAction != now+int64(ds18b20.ConversionWait12Bit) {
		t.Fatal("the conversion wait must start after the successful retry")
	}
}
