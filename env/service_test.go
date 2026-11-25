package env

import (
	"reflect"
	"testing"
)

func TestEnvIsTruthyDefault(t *testing.T) {
	m := NewService()

	// Default-true when unset.
	if !m.IsTruthy("EZX_TEST_UNSET", "true") {
		t.Error("IsTruthy(unset, true) = false, want true (default-true)")
	}
	// Default-false when unset.
	if m.IsTruthy("EZX_TEST_UNSET2", "false") {
		t.Error("IsTruthy(unset, false) = true, want false")
	}
	// No default: unset is falsy.
	if m.IsTruthy("EZX_TEST_UNSET3") {
		t.Error("IsTruthy(unset) = true, want false")
	}

	// Set value overrides the default.
	t.Setenv("EZX_TEST_SET_TRUE", "false")
	if m.IsTruthy("EZX_TEST_SET_TRUE", "true") {
		t.Error("IsTruthy(set=false, default true) = true, want false (set overrides)")
	}
	t.Setenv("EZX_TEST_SET_FALSE", "1")
	if !m.IsTruthy("EZX_TEST_SET_FALSE", "false") {
		t.Error("IsTruthy(set=1, default false) = false, want true (set overrides)")
	}

	// Empty string env: treated as unset, default applies.
	t.Setenv("EZX_TEST_EMPTY", "")
	if !m.IsTruthy("EZX_TEST_EMPTY", "true") {
		t.Error("IsTruthy(empty, true) = false, want true (empty falls back to default)")
	}
}

func TestEnvInt(t *testing.T) {
	m := NewService()
	t.Setenv("EZX_INT", "42")
	n, err := m.Int("EZX_INT")
	if err != nil || n != 42 {
		t.Fatalf("Int = %d, %v; want 42", n, err)
	}
	// default when unset
	if n, err := m.Int("EZX_INT_UNSET", 7); err != nil || n != 7 {
		t.Fatalf("Int(unset, 7) = %d, %v; want 7", n, err)
	}
	// non-integer throws
	t.Setenv("EZX_BAD_INT", "abc")
	if _, err := m.Int("EZX_BAD_INT"); err == nil {
		t.Fatal("Int(non-integer) should error")
	}
}

func TestEnvBool(t *testing.T) {
	m := NewService()
	t.Setenv("EZX_BOOL", "true")
	if !m.Bool("EZX_BOOL") {
		t.Fatal("Bool(true) = false, want true")
	}
	t.Setenv("EZX_BOOL", "off")
	if m.Bool("EZX_BOOL") {
		t.Fatal("Bool(off) = true, want false")
	}
	if m.Bool("EZX_BOOL_UNSET") {
		t.Fatal("Bool(unset) = true, want false")
	}
	if !m.Bool("EZX_BOOL_UNSET", true) {
		t.Fatal("Bool(unset, true) = false, want true")
	}
}

func TestEnvList(t *testing.T) {
	m := NewService()
	t.Setenv("EZX_LIST", "a, b,,c")
	got := m.List("EZX_LIST", ",")
	want := []string{"a", "b", "c"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("List = %v, want %v", got, want)
	}
	// unset returns default (or empty)
	if got := m.List("EZX_LIST_UNSET", ","); len(got) != 0 {
		t.Fatalf("List(unset) = %v, want empty", got)
	}
	if got := m.List("EZX_LIST_UNSET", ",", []string{"x"}); !reflect.DeepEqual(got, []string{"x"}) {
		t.Fatalf("List(unset, def) = %v, want [x]", got)
	}
}

func TestEnvGetAndHas(t *testing.T) {
	m := NewService()
	t.Setenv("EZX_GET_SET", "hello")
	if got := m.Get("EZX_GET_SET"); got != "hello" {
		t.Errorf("Get(set) = %q, want hello", got)
	}
	if !m.Has("EZX_GET_SET") {
		t.Error("Has(set) = false, want true")
	}
	if got := m.Get("EZX_GET_UNSET", "def"); got != "def" {
		t.Errorf("Get(unset, def) = %q, want def", got)
	}
	if m.Has("EZX_GET_UNSET") {
		t.Error("Has(unset) = true, want false")
	}
}
