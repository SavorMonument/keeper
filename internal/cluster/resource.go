package cluster

type HealthState int

const (
	HealthStateInitializing HealthState = iota
	HealthStateHealthy
	HealthStateUnhealthy
)
