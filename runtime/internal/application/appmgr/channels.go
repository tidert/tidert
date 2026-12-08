package appmgr

import "gopkg.in/yaml.v3"

type channelCfg struct {
	Server    bool   `yaml:"server"`
	Hub       bool   `yaml:"hub"`
	Provision string `yaml:"provision"`
}

func hubProvisionedApps() []string {
	var out []string
	for name, c := range loadChannels() {
		if c.Server && c.Provision == "hub" {
			out = append(out, name)
		}
	}
	return out
}

func loadChannels() map[string]channelCfg {
	data, err := builtinFS.ReadFile("builtins/channels.yaml")
	if err != nil {
		return map[string]channelCfg{}
	}
	var doc struct {
		Apps map[string]channelCfg `yaml:"apps"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil || doc.Apps == nil {
		return map[string]channelCfg{}
	}
	return doc.Apps
}

func builtinVersion(name string) string {
	data, err := builtinFS.ReadFile("builtins/" + name + "/app.yaml")
	if err != nil {
		return ""
	}
	var doc struct {
		App struct {
			Version string `yaml:"version"`
		} `yaml:"app"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return ""
	}
	return doc.App.Version
}
