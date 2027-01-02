package errors

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestError_Error(t *testing.T) {
	req := require.New(t)

	err := New(KindInternal, "test error")
	req.Equal("test error", err.Error())
}

func TestError_Safe(t *testing.T) {
	req := require.New(t)

	err := New(KindInternal, "test")
	req.True(err.Safe())
}

func TestError_Wrap(t *testing.T) {
	req := require.New(t)

	wrapped := fmt.Errorf("original error")
	err := New(KindInternal, "wrapped").Wrap(wrapped)

	req.Equal("wrapped", err.Error())
	req.Equal(wrapped, err.Unwrap())
}

func TestError_Meta(t *testing.T) {
	req := require.New(t)

	err := New(KindInternal, "test", Meta("key", "value"))
	meta := err.Meta()
	req.Equal("value", meta.AsString("key"))
}

func TestError_Apply(t *testing.T) {
	req := require.New(t)

	err := New(KindInternal, "test").Apply(
		Meta("a", 1),
		Meta("b", "two"),
	)

	req.Equal(1, err.Meta().AsInt("a"))
	req.Equal("two", err.Meta().AsString("b"))
}

func TestError_Is(t *testing.T) {
	req := require.New(t)

	err1 := New(KindNotFound, "not found")
	err2 := New(KindNotFound, "not found")
	err3 := New(KindNotFound, "different")

	req.True(errors.Is(err1, err2))
	req.False(errors.Is(err1, err3))
}

func TestError_Unwrap(t *testing.T) {
	req := require.New(t)

	original := fmt.Errorf("base")
	wrapped := New(KindInternal, "wrapped").Wrap(original)

	unwrapped := Unwrap(wrapped)
	req.Equal(original, unwrapped)
}

func TestError_UnwrapNil(t *testing.T) {
	req := require.New(t)

	err := New(KindInternal, "no wrap")
	req.Equal(err, Unwrap(err))
}

func TestPlain(t *testing.T) {
	req := require.New(t)

	err := Plain(KindNotFound, "plain error")
	req.Equal("plain error", err.Error())
	req.True(err.Safe())
}

func TestNewf(t *testing.T) {
	req := require.New(t)

	err := Newf(KindInvalidData, "value %s is %d", "age", -1)
	req.Equal("value age is -1", err.Error())
}

func TestKind_HttpStatus(t *testing.T) {
	req := require.New(t)

	req.Equal(400, kind(KindInvalidData).httpStatus())
	req.Equal(404, kind(KindNotFound).httpStatus())
	req.Equal(409, kind(KindStaleData).httpStatus())
	req.Equal(409, kind(KindDuplicateData).httpStatus())
	req.Equal(401, kind(KindUnauthorized).httpStatus())
	req.Equal(403, kind(KindUnauthenticated).httpStatus())
	req.Equal(500, kind(KindInternal).httpStatus())
	req.Equal(500, kind(KindStore).httpStatus())
	req.Equal(500, kind(KindObjStore).httpStatus())
	req.Equal(500, kind(KindExternal).httpStatus())
	req.Equal(500, kind(KindAutomation).httpStatus())
	req.Equal(400, kind(KindSensitiveData).httpStatus())
}

func TestKind_Constructors(t *testing.T) {
	req := require.New(t)

	err := Internal("internal error")
	req.True(IsInternal(err))
	req.False(IsStore(err))

	err = Store("store error")
	req.True(IsStore(err))
	req.False(IsInternal(err))

	err = ObjStore("objstore error")
	req.True(IsObjStore(err))

	err = InvalidData("invalid data")
	req.True(IsInvalidData(err))

	err = NotFound("not found")
	req.True(IsNotFound(err))

	err = StaleData("stale data")
	req.True(IsStaleData(err))

	err = DuplicateData("duplicate")
	req.True(IsDuplicateData(err))

	err = SensitiveData("sensitive")
	req.True(IsSensitiveData(err))

	err = Unauthorized("unauthorized")
	req.True(IsUnauthorized(err))

	err = Unauthenticated("unauthenticated")
	req.True(IsUnauthenticated(err))

	err = External("external")
	req.True(IsExternal(err))

	err = Automation("automation")
	req.True(IsAutomation(err))
}

func TestIsKind(t *testing.T) {
	req := require.New(t)

	err := New(KindNotFound, "test")
	req.True(IsKind(err, KindNotFound))
	req.False(IsKind(err, KindInternal))
	req.False(IsKind(fmt.Errorf("plain"), KindNotFound))
}

func TestIsAny(t *testing.T) {
	req := require.New(t)

	req.True(IsAny(New(KindInternal, "test")))
	req.False(IsAny(fmt.Errorf("plain")))
	req.False(IsAny(nil))
}

func TestMeta_StringKeys(t *testing.T) {
	req := require.New(t)

	m := meta{
		"abc": 1,
		"b":   2,
		"a":   3,
	}

	ml, kk := m.StringKeys()
	req.Equal(3, ml)
	req.Equal([]string{"a", "abc", "b"}, kk)
}

func TestMeta_AsString(t *testing.T) {
	req := require.New(t)

	m := meta{"key": "value", "num": 42}
	req.Equal("value", m.AsString("key"))
	req.Equal("", m.AsString("missing"))
	req.Equal("", m.AsString("num")) // not a string
}

func TestMeta_AsInt(t *testing.T) {
	req := require.New(t)

	m := meta{"key": "value", "num": 42}
	req.Equal(42, m.AsInt("num"))
	req.Equal(0, m.AsInt("missing"))
	req.Equal(0, m.AsInt("key")) // not an int
}

func TestMeta_MarshalJSON(t *testing.T) {
	req := require.New(t)

	m := meta{"b": 2, "a": "val"}
	data, err := json.Marshal(m)
	req.NoError(err)

	var result map[string]interface{}
	req.NoError(json.Unmarshal(data, &result))
	req.Equal("val", result["a"])
	req.Equal(float64(2), result["b"])
}

func TestMetaPairs(t *testing.T) {
	req := require.New(t)

	m := meta{"key": "value", "num": 42}
	pairs := m.pairs()
	req.Equal(4, len(pairs))
}

func TestModifiers_Meta(t *testing.T) {
	req := require.New(t)

	err := New(KindInternal, "test", Meta("str", "hello"), Meta("num", 123))
	req.Equal("hello", err.Meta().AsString("str"))
	req.Equal(123, err.Meta().AsInt("num"))
}

func TestModifiers_MetaTrim(t *testing.T) {
	req := require.New(t)

	err := New(KindInternal, "test", Meta("a", 1), Meta("b", 2)).Apply(MetaTrim("a"))
	req.Equal("", err.Meta().AsString("a"))
	req.Equal(2, err.Meta().AsInt("b"))
}

func TestModifiers_Wrap(t *testing.T) {
	req := require.New(t)

	original := fmt.Errorf("original")
	err := New(KindInternal, "test").Apply(Wrap(original))

	req.Equal("test", err.Error())
	req.Equal(original, err.Unwrap())
}

func TestAddNodeStack(t *testing.T) {
	req := require.New(t)

	nodeStack := []string{
		"Object.exec (/path/to/file.js:42:11)",
	}

	err := New(KindInternal, "test").Apply(AddNodeStack(nodeStack))
	req.Len(err.stack, 1)
	req.Equal("/path/to/file.js", err.stack[0].File)
	req.Equal(42, err.stack[0].Line)
}

func TestStackSkip(t *testing.T) {
	req := require.New(t)

	err := New(KindInternal, "test")
	req.GreaterOrEqual(len(err.stack), 0)

	// Skip fewer frames than available
	if len(err.stack) > 0 {
		err2 := err.Apply(StackSkip(1))
		req.Len(err2.stack, len(err.stack)-1)
	}
}

func TestStackTrim(t *testing.T) {
	req := require.New(t)

	err := New(KindInternal, "test")
	req.GreaterOrEqual(len(err.stack), 0)

	err2 := err.Apply(StackTrim(100))
	req.Nil(err2.stack)
}

func TestStackTrimAtFn(t *testing.T) {
	req := require.New(t)

	err := New(KindInternal, "test")
	err2 := err.Apply(StackTrimAtFn("nonexistent"))
	req.Len(err2.stack, len(err.stack))
}

func TestError_Stack(t *testing.T) {
	req := require.New(t)

	err := New(KindInternal, "test")
	err.Stack(2)
	req.NotNil(err.stack)
}

func TestMarshalJSON(t *testing.T) {
	req := require.New(t)

	err := New(KindNotFound, "not found", Meta("code", "404"))
	data, err2 := json.Marshal(err)
	req.NoError(err2)

	var result map[string]interface{}
	req.NoError(json.Unmarshal(data, &result))
	req.Equal("not found", result["message"])
}

func TestAs(t *testing.T) {
	req := require.New(t)

	err := New(KindNotFound, "test")
	var target *Error
	req.True(As(err, &target))
	req.Equal("test", target.Error())
}

func TestIs_Alias(t *testing.T) {
	req := require.New(t)

	err := New(KindNotFound, "test")
	target := New(KindNotFound, "test")
	req.True(Is(err, target))
}
