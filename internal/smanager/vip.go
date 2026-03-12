package smanager

import "keeper/internal/vip"

type realVIPManager struct{}

func (r *realVIPManager) AddVIP(ifaceName, vipAddr string) error {
	return vip.AddVIP(ifaceName, vipAddr)
}

func (r *realVIPManager) DelVIP(ifaceName, vipAddr string) error {
	return vip.DelVIP(ifaceName, vipAddr)
}
