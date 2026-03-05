package cluster

import "keeper/internal/vip"

// VIPManager abstracts virtual IP operations for testability.
type VIPManager interface {
	AddVIP(ifaceName, vipAddr string) error
	DelVIP(ifaceName, vipAddr string) error
}

// realVIPManager uses the vip package
type realVIPManager struct{}

func (r *realVIPManager) AddVIP(ifaceName, vipAddr string) error {
	return vip.AddVIP(ifaceName, vipAddr)
}

func (r *realVIPManager) DelVIP(ifaceName, vipAddr string) error {
	return vip.DelVIP(ifaceName, vipAddr)
}
