package pdf

import "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"

// SourceValue projects a dictionary entry into a typed source fact while
// preserving absence, null and an invalid type. Unlike the physical SyntaxValue
// tree, it contains only the declared type. Consumers apply optional defaults.
type SourceValue[T any] struct {
	State SourceState `json:"state"`
	Value *T          `json:"value,omitempty"`
}

func syntaxState(d types.Dict, key string) SourceState {
	o, exists := d[key]
	if !exists {
		return StateMissing
	}
	if o == nil {
		return StateNull
	}
	return StatePresent
}

func sourceValue[T any](d types.Dict, key string, convert func(types.Object) (T, bool)) SourceValue[T] {
	f := SourceValue[T]{State: syntaxState(d, key)}
	if f.State != StatePresent {
		return f
	}
	v, ok := convert(d[key])
	if !ok {
		f.State = StateUnsupported
	} else {
		f.Value = &v
	}
	return f
}
