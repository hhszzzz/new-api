package service

import "time"

// configuredLimit normalizes optional rate-limit settings consistently for
// channel and user admission paths.
func configuredLimit(value *int) int {
	if value == nil || *value <= 0 {
		return 0
	}
	return *value
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

// startRateLimitLeaseRenewal owns the shared ticker lifecycle for channel and
// user concurrency leases. Lease-specific Redis operations stay with callers.
func startRateLimitLeaseRenewal(stop <-chan struct{}, done chan<- struct{}, renewEvery time.Duration, renew func()) {
	go func() {
		defer close(done)
		ticker := time.NewTicker(renewEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				renew()
			case <-stop:
				return
			}
		}
	}()
}
