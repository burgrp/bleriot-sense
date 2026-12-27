package sense

import (
	"math/rand/v2"
	"time"

	"github.com/burgrp/bleriot-sense/fw/v2/spec"
	"github.com/burgrp/tinygo-drivers/onewire/ds18b20"
)

const (
	defaultDS18B20FailureThreshold = 10
	ds18b20SampleJitter            = 10 * time.Millisecond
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
	failures          [spec.MaxDS18B20Sensors]uint8
	failureThreshold  uint8
	count             uint8
	index             uint8
	phase             ds18b20Phase
}

func newDS18B20Sampler(config spec.Config) ds18b20Sampler {
	threshold := config.DS18B20FailureThreshold
	if threshold == 0 {
		threshold = defaultDS18B20FailureThreshold
	}
	return ds18b20Sampler{
		count:            uint8(min(max(len(config.DS18B20Sensors), 1), spec.MaxDS18B20Sensors)),
		failureThreshold: threshold,
	}
}

func (s *ds18b20Sampler) read(index int) (value int32, null bool) {
	if s.ready&(uint32(1)<<index) == 0 {
		return 0, true
	}
	return s.samples[index], false
}

func (s *ds18b20Sampler) miss(index uint8) {
	if s.failures[index] < s.failureThreshold {
		s.failures[index]++
	}
	if s.failures[index] >= s.failureThreshold {
		s.ready &^= uint32(1) << index
	}
}

func (s *ds18b20Sampler) complete(status ds18b20.Status, sample int16, now, interval int64) {
	busFault := status == ds18b20.StatusNoPresence || status == ds18b20.StatusBusStuckLow
	if busFault || (s.phase == ds18b20StartConversion && status != ds18b20.StatusOK) {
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
		s.configured &^= mask
		if s.phase == ds18b20ReadSensors {
			s.miss(s.index)
		}
	} else if s.phase == ds18b20Configure {
		s.configured |= mask
	} else {
		s.samples[s.index] = int32(sample)
		s.failures[s.index] = 0
		s.ready |= mask
	}
	s.index++
}

func (s *ds18b20Sampler) finish(now, interval int64) {
	// Only completed read slots already have a result for this cycle.
	if s.phase != ds18b20ReadSensors {
		s.index = 0
	}
	for ; s.index < s.count; s.index++ {
		s.miss(s.index)
	}

	start := s.conversionStarted
	if start == 0 {
		start = now
	}
	s.nextAction = max(now, start+interval) + int64(rand.N(ds18b20SampleJitter))
	s.conversionStarted = 0
	s.index = 0
	s.phase = ds18b20Configure
}
