package jsonstr

// Embedded types for the generated embedding matrix
// (r115redact_embed_gen_test.go, made by r115redact_embed_gen.go).

type R115EA struct {
	X int
	Y any
}
type R115EB struct {
	X int
	W string `json:"w"`
}
type r115ea struct {
	X int
	Y any
}
type R115EM struct{ X int }

func (R115EM) MarshalJSON() ([]byte, error) { return []byte(`{"em":1}`), nil }

type R115EP struct{ X int }

func (*R115EP) MarshalJSON() ([]byte, error) { return []byte(`{"ep":1}`), nil }

type R115ET struct{ X int }

func (R115ET) MarshalText() ([]byte, error) { return []byte("et"), nil }

type R115EPT struct{ X int }

func (*R115EPT) MarshalText() ([]byte, error) { return []byte("ept"), nil }

type r115eM struct {
	X int
	Y any
}

func (r115eM) MarshalJSON() ([]byte, error) { return []byte(`{"eM":1}`), nil }

type r115eP struct {
	X int
	Y any
}

func (*r115eP) MarshalJSON() ([]byte, error) { return []byte(`{"eP":1}`), nil }

type R115ES string
type r115es string
type R115EI int
