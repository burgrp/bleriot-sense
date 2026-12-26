package sense

import (
	"time"

	"github.com/burgrp/bleriot-sense/fw/v2/spec"
	"github.com/burgrp/tinygo-drivers/onewire/ds18b20"
)

const (
	ds18b20MaxRetries = 2
	ds18b20RetryDelay = 10 * time.Millisecond
)

type ds18b20Phase uint8

const (
	ds18b20Configure ds18b20Phase = iota
	ds18b20StartConversion
	ds18b20WaitConversion
	ds18b20ReadSensors
)

type ds18b20Sampler struct {
	samples           [spec.MaxDS18B20Sensors]int32
	nextAction        int64
	conversionStarted int64
	ready             uint32
	configured        uint32
	index             uint8
	phase             ds18b20Phase
	retries           uint8
}

func (s *ds18b20Sampler) read(index int) (value int32, null bool) {
	if s.ready&(uint32(1)<<index) == 0 {
		return 0, true
	}
	return s.samples[index], false
}

func (s *ds18b20Sampler) complete(status ds18b20.Status, sample int16, now, interval int64) {
	busFault := status == ds18b20.StatusNoPresence || status == ds18b20.StatusBusStuckLow
	retryable := busFault || status == ds18b20.StatusScratchpadCRC || status == ds18b20.StatusInvalidScratchpad
	if retryable && s.retries < ds18b20MaxRetries {
		// Keep the same phase, sensor and cached value until the operation completes.
		s.retries++
		s.nextAction = now + int64(ds18b20RetryDelay)
		return
	}
	s.retries = 0

	if busFault || (s.phase == ds18b20StartConversion && status != ds18b20.StatusOK) {
		s.ready = 0
		s.configured = 0
		s.finish(now, interval)
		return
	}
	if s.phase == ds18b20StartConversion {
		s.conversionStarted = now
		s.nextAction = now + int64(ds18b20.ConversionWait12Bit)
		s.phase = ds18b20WaitConversion
		return
	}

	mask := uint32(1) << s.index
	if status != ds18b20.StatusOK {
		s.ready &^= mask
		s.configured &^= mask
	} else if s.phase == ds18b20Configure {
		s.configured |= mask
	} else {
		s.samples[s.index] = int32(sample)
		s.ready |= mask
	}
	s.index++
}

func (s *ds18b20Sampler) finish(now, interval int64) {
	start := s.conversionStarted
	if start == 0 {
		start = now
	}
	s.nextAction = max(now, start+interval)
	s.conversionStarted = 0
	s.index = 0
	s.phase = ds18b20Configure
}
