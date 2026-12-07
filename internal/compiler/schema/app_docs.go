package schema

type DocsBlock struct {
	Readme string     `yaml:"readme,omitempty" json:"readme,omitempty"`
	Pages  []DocsPage `yaml:"pages,omitempty" json:"pages,omitempty"`
}

type DocsPage struct {
	ID      string `yaml:"id" json:"id"`
	Title   string `yaml:"title" json:"title"`
	Path    string `yaml:"path" json:"path"`
	Section string `yaml:"section,omitempty" json:"section,omitempty"`
}
