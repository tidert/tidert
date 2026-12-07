//go:build !treesitter

package codeast

type Symbol struct {
	Name  string
	Kind  string
	Start int
	End   int
	Body  string
	Calls []string
}

type FileParse struct {
	Syms    []Symbol
	Imports []string
}

type Chunk struct {
	Path   string
	Symbol string
	Kind   string
	Line   int
	Text   string
}

func Supported(string) bool                      { return false }
func ParseFile(string, []byte) (FileParse, bool) { return FileParse{}, false }
func Chunks(string, []byte) []Chunk              { return nil }
