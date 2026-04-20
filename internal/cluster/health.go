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
	startState bool,
) {
	threshold := (checkPoolSize + 1) / 2
	checks := util.NewRollingSlice[bool](checkPoolSize)
	stateCheckCh := make(chan bool, 10)
	ticker := time.NewTicker(checkInterval)
	isHealthy := startState
	initializing := true

	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case check := <-stateCheckCh:
				checks.Add(check)

				if isHealthy && checks.Count(false) >= threshold {
					isHealthy = false
					stateCh <- isHealthy
					initializing = false
				} else if !isHealthy && checks.Count(true) >= threshold {
					isHealthy = true
					stateCh <- isHealthy
					initializing = false
				} else if initializing && checks.AtCapacity() {
					stateCh <- isHealthy
					initializing = false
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
