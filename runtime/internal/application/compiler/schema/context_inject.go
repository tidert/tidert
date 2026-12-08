package schema

type ContextBlock struct {
	Sections []ContextSection `yaml:"sections,omitempty" json:"sections,omitempty"`
}

type ContextSection struct {
	ID       string   `yaml:"id,omitempty" json:"id,omitempty"`
	Title    string   `yaml:"title,omitempty" json:"title,omitempty"`
	Text     string   `yaml:"text,omitempty" json:"text,omitempty"`
	Template string   `yaml:"template,omitempty" json:"template,omitempty"`
	Builtin  string   `yaml:"builtin,omitempty" json:"builtin,omitempty"`
	File     string   `yaml:"file,omitempty" json:"file,omitempty"`
	Files    []string `yaml:"files,omitempty" json:"files,omitempty"`
	Dir      string   `yaml:"dir,omitempty" json:"dir,omitempty"`
	Optional bool     `yaml:"optional,omitempty" json:"optional,omitempty"`
	Writable bool     `yaml:"writable,omitempty" json:"writable,omitempty"`
	When     string   `yaml:"when,omitempty" json:"when,omitempty"`
	Priority int      `yaml:"priority,omitempty" json:"priority,omitempty"`
}
