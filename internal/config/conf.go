// Package config provides configuration structures and functions for the application.
package config

import (
	"log"
	"os"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Debug bool
	Nodes []struct {
		Name         string `yaml:"name"`
		IP           string `yaml:"ip"`
		VIPInterface string `yaml:"vip_interface"`
		SSHUser      string `yaml:"ssh_user"`
		DRDBDisk     string `yaml:"drbd_disk"`
	} `yaml:"nodes"`
	Cluster struct {
		HearthbeatIntervalSec int    `yaml:"heartbeat_interval_sec"`
		IP                    string `yaml:"ip"`
		StoragePath           string `yaml:"storage_path"`
		ServiceRepoURL        string `yaml:"service_repo_url"`
		GatewayAsWitness      bool   `yaml:"gateway_as_witness"`
		ZMQStartPort          int    `yaml:"zmq_start_port"`
	} `yaml:"cluster"`
	DRBD struct {
		ResourceName string `yaml:"resource_name"`
		Device       string `yaml:"device"`
	} `yaml:"drbd"`
	GatewayURI  string `yaml:"gateway_uri"`
	InstallPath string `yaml:"deploy_location"`
}

func FromFile(path string) (*Config, error) {
	config := &Config{}

	yamlData, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	if err = yaml.Unmarshal([]byte(yamlData), &config); err != nil {
		log.Fatalf("error: %v", err)
	}

	return config, nil
}
