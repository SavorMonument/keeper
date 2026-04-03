package cluster

import (
	"context"
	"time"

	"keeper/internal/util"
)

func startHealthCheck(
	ctx context.Context,
	stateCh chan<- bool,
	f func() bool,
	checkPoolSize int,
	checkInterval time.Duration,
) {
	threshold := (checkPoolSize + 1) / 2
	checks := util.NewRollingSlice[bool](checkPoolSize)
	stateCheckCh := make(chan bool, 10)
	ticker := time.NewTicker(checkInterval)
	curentState := StateUnreachable

	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case check := <-stateCheckCh:
				checks.Add(check)

				if curentState == StateUnreachable {
					if checks.Count(true) >= threshold {
						curentState = StateHealthy
						stateCh <- true
					} else if checks.Count(false) >= threshold {
						curentState = StateUnhealthy
						stateCh <- false
					}
				} else if curentState == StateHealthy && checks.Count(false) >= threshold {
					curentState = StateUnhealthy
					stateCh <- false
				} else if curentState == StateUnhealthy && checks.Count(true) >= threshold {
					curentState = StateHealthy
					stateCh <- true
				}

			case <-ticker.C:
				stateCheckCh <- f()
			}
		}
	}()
}

func startStateHearthbeat(
	ctx context.Context,
	nodeID int,
	outgoingEventCh chan<- *Event,
) {
	ticker := time.NewTicker(5 * time.Second)

	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				outgoingEventCh <- NewHeartbeatEvent(HeartbeatEventData{
					ID:        nodeID,
					Timestamp: time.Now().Unix(),
				})
			}
		}
	}()
}
