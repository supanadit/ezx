package scriptengine

import (
	"fmt"
	"reflect"
	"strings"
	"unicode"

	"github.com/grafana/sobek"
)

// Invoke calls fn — a callable sobek value delivered by reflection binding.
// For an `any` parameter sobek delivers a native wrapper of type
// func(sobek.FunctionCall) sobek.Value; direct sobek.Callable / sobek.Value
// shapes are accepted too. Args are converted from Go values and the result is
// exported to a plain Go value.
func Invoke(vm *sobek.Runtime, fn any, args ...any) (any, error) {
	var callable sobek.Callable
	switch v := fn.(type) {
	case sobek.Callable:
		callable = v
	case sobek.Value:
		f, ok := sobek.AssertFunction(v)
		if !ok {
			return nil, fmt.Errorf("handler is not a callable script function")
		}
		callable = f
	case func(sobek.FunctionCall) sobek.Value:
		wrapped := func(this sobek.Value, callArgs ...sobek.Value) (sobek.Value, error) {
			return v(sobek.FunctionCall{This: this, Arguments: callArgs}), nil
		}
		callable = wrapped
	default:
		return nil, fmt.Errorf("handler is not a callable script function")
	}
	goArgs := make([]sobek.Value, len(args))
	for j, a := range args {
		goArgs[j] = vm.ToValue(a)
	}
	res, err := callable(sobek.Undefined(), goArgs...)
	if err != nil {
		return nil, err
	}
	if res == nil || sobek.IsUndefined(res) || sobek.IsNull(res) {
		return nil, nil
	}
	return res.Export(), nil
}

// NewFieldNameMapper returns the struct-field mapper used for host modules: an
// explicit `goja:"..."` tag wins, otherwise lower-case leading acronyms (FS→fs,
// TCP→tcp) or the first letter of a camelCase name.
func NewFieldNameMapper() sobek.FieldNameMapper { return tagMapper{} }

type tagMapper struct{}

// FieldName implements sobek.FieldNameMapper.
func (tagMapper) FieldName(_ reflect.Type, f reflect.StructField) string {
	if tag := f.Tag.Get("goja"); tag != "" {
		return tag
	}
	return LowerName(f.Name)
}

// MethodName implements sobek.FieldNameMapper.
func (tagMapper) MethodName(_ reflect.Type, m reflect.Method) string { return LowerName(m.Name) }

// LowerName lower-cases a leading acronym (all-caps run) or just the first
// letter. e.g. FS→fs, TCPHost→tcpHost, BinaryPath→binaryPath.
func LowerName(s string) string {
	if s == "" {
		return s
	}
	i := 0
	for i < len(s) && s[i] >= 'A' && s[i] <= 'Z' {
		i++
	}
	if i == len(s) {
		return strings.ToLower(s)
	}
	if i > 1 && i < len(s) && s[i] >= 'a' && s[i] <= 'z' {
		i--
	}
	return string(unicode.ToLower(rune(s[0]))) + s[1:]
}
