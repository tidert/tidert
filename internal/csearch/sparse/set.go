package sparse

type Set struct {
	dense  []uint32
	sparse []uint32
}

func NewSet(max uint32) *Set {
	return &Set{
		sparse: make([]uint32, max),
	}
}

func (s *Set) Init(max uint32) {
	s.sparse = make([]uint32, max)
}

func (s *Set) Reset() {
	s.dense = s.dense[:0]
}

func (s *Set) Add(x uint32) {
	v := s.sparse[x]
	if v < uint32(len(s.dense)) && s.dense[v] == x {
		return
	}
	n := len(s.dense)
	s.sparse[x] = uint32(n)
	s.dense = append(s.dense, x)
}

func (s *Set) Has(x uint32) bool {
	v := s.sparse[x]
	return v < uint32(len(s.dense)) && s.dense[v] == x
}

func (s *Set) Dense() []uint32 {
	return s.dense
}

func (s *Set) Len() int {
	return len(s.dense)
}
