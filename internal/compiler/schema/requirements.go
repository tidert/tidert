package schema

type Requirement struct {
	ID          string                      `yaml:"id" json:"id"`
	Bin         string                      `yaml:"bin,omitempty" json:"bin,omitempty"`
	Version     string                      `yaml:"version,omitempty" json:"version,omitempty"`
	Label       string                      `yaml:"label,omitempty" json:"label,omitempty"`
	Description string                      `yaml:"description,omitempty" json:"description,omitempty"`
	Check       string                      `yaml:"check,omitempty" json:"check,omitempty"`
	Platforms   map[string]PlatformArtifact `yaml:"platforms" json:"platforms"`
}

type PlatformArtifact struct {
	URL       string `yaml:"url" json:"url"`
	SHA256    string `yaml:"sha256" json:"sha256"`
	Format    string `yaml:"format,omitempty" json:"format,omitempty"`
	Path      string `yaml:"path,omitempty" json:"path,omitempty"`
	SizeBytes int64  `yaml:"size_bytes,omitempty" json:"size_bytes,omitempty"`
}

func (r Requirement) EffectiveBin() string {
	if r.Bin != "" {
		return r.Bin
	}
	return r.ID
}

func (r Requirement) EffectiveLabel() string {
	if r.Label != "" {
		return r.Label
	}
	return r.ID
}
