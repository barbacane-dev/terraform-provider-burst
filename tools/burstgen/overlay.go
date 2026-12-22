package main

import (
	"bytes"
	"fmt"

	yaml "github.com/pb33f/go-yaml"
)

// overlay is api/resources.yaml: what the provider needs to know about each
// marked resource beyond what the spec says. Field lists hold API names.
type overlay struct {
	Resources map[string]resourceSettings `yaml:"resources"`
}

type resourceSettings struct {
	Description string             `yaml:"description"`
	DataSource  *dataSourceSetting `yaml:"data_source"`
	Ignore      []string           `yaml:"ignore"`
	Sensitive   []string           `yaml:"sensitive"`
	Volatile    []string           `yaml:"volatile"`
	Patterns    map[string]string  `yaml:"patterns"`
	Hooks       bool               `yaml:"hooks"`
}

type dataSourceSetting struct {
	Description string   `yaml:"description"`
	Lookup      []string `yaml:"lookup"`
}

func parseOverlay(b []byte) (*overlay, error) {
	var ov overlay
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&ov); err != nil {
		return nil, err
	}
	if len(ov.Resources) == 0 {
		return nil, fmt.Errorf("no resources")
	}
	return &ov, nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
