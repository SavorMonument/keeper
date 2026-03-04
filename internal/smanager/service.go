package smanager

type ServiceManager interface {
	StartServices() error
	StopServices() error
}
