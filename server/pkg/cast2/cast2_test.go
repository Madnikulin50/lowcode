package cast2

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/madnikulin50/lowcode/server/pkg/id"
	"github.com/stretchr/testify/require"
)

func TestID(t *testing.T) {
	req := require.New(t)

	t.Run("valid numeric string", func(t *testing.T) {
		var out id.ID
		err := ID("12345", &out)
		req.NoError(err)
		req.False(out.IsZero())
	})

	t.Run("valid UUID string", func(t *testing.T) {
		var out id.ID
		err := ID("019864d2-3d93-7a86-9012-ec15f6358ab0", &out)
		req.NoError(err)
		req.False(out.IsZero())
	})

	t.Run("empty string", func(t *testing.T) {
		var out id.ID
		err := ID("", &out)
		req.NoError(err)
		req.True(out.IsZero())
	})

	t.Run("invalid string too long", func(t *testing.T) {
		var out id.ID
		err := ID("not-a-valid-id-with-very-long-name-that-exceeds-limit", &out)
		req.Error(err)
	})

	t.Run("from int", func(t *testing.T) {
		var out id.ID
		err := ID(42, &out)
		req.NoError(err)
		req.False(out.IsZero())
	})

	t.Run("from int64", func(t *testing.T) {
		var out id.ID
		err := ID(int64(99), &out)
		req.NoError(err)
		req.False(out.IsZero())
	})

	t.Run("from float", func(t *testing.T) {
		var out id.ID
		err := ID(3.14, &out)
		req.Error(err)
	})
}

func TestAnys(t *testing.T) {
	req := require.New(t)

	t.Run("empty", func(t *testing.T) {
		out := Anys[string]()
		req.NotNil(out)
		req.Empty(out)
	})

	t.Run("single element", func(t *testing.T) {
		out := Anys("hello")
		req.Len(out, 1)
		req.Equal("hello", out[0])
	})

	t.Run("multiple elements", func(t *testing.T) {
		out := Anys("a", "b", "c")
		req.Len(out, 3)
		req.Equal("a", out[0])
		req.Equal("b", out[1])
		req.Equal("c", out[2])
	})

	t.Run("mixed types", func(t *testing.T) {
		out := Anys(1, "two", 3.0)
		req.Len(out, 3)
		req.Equal(1, out[0])
		req.Equal("two", out[1])
		req.Equal(3.0, out[2])
	})

	t.Run("ints", func(t *testing.T) {
		out := Anys(1, 2, 3)
		req.Len(out, 3)
		req.Equal(1, out[0])
		req.Equal(2, out[1])
		req.Equal(3, out[2])
	})
}

func TestString(t *testing.T) {
	req := require.New(t)

	var out string

	t.Run("string", func(t *testing.T) {
		out = ""
		err := String("hello", &out)
		req.NoError(err)
		req.Equal("hello", out)
	})

	t.Run("int", func(t *testing.T) {
		out = ""
		err := String(42, &out)
		req.NoError(err)
		req.Equal("42", out)
	})

	t.Run("float", func(t *testing.T) {
		out = ""
		err := String(3.14, &out)
		req.NoError(err)
		req.Equal("3.14", out)
	})

	t.Run("bool", func(t *testing.T) {
		out = ""
		err := String(true, &out)
		req.NoError(err)
		req.Equal("true", out)
	})

	t.Run("nil", func(t *testing.T) {
		out = "notempty"
		err := String(nil, &out)
		req.NoError(err)
		req.Equal("", out)
	})

	t.Run("bytes", func(t *testing.T) {
		out = ""
		err := String([]byte("bytes"), &out)
		req.NoError(err)
		req.Equal("bytes", out)
	})
}

func TestBool(t *testing.T) {
	req := require.New(t)

	var out bool

	t.Run("true", func(t *testing.T) {
		out = false
		err := Bool(true, &out)
		req.NoError(err)
		req.True(out)
	})

	t.Run("false", func(t *testing.T) {
		out = true
		err := Bool(false, &out)
		req.NoError(err)
		req.False(out)
	})

	t.Run("string true", func(t *testing.T) {
		out = false
		err := Bool("true", &out)
		req.NoError(err)
		req.True(out)
	})

	t.Run("string false", func(t *testing.T) {
		out = true
		err := Bool("false", &out)
		req.NoError(err)
		req.False(out)
	})

	t.Run("integer 1", func(t *testing.T) {
		out = false
		err := Bool(1, &out)
		req.NoError(err)
		req.True(out)
	})

	t.Run("integer 0", func(t *testing.T) {
		out = true
		err := Bool(0, &out)
		req.NoError(err)
		req.False(out)
	})

	t.Run("empty string", func(t *testing.T) {
		out = true
		err := Bool("", &out)
		req.NoError(err)
		req.False(out)
	})
}

func TestFloat64(t *testing.T) {
	req := require.New(t)

	var out float64

	t.Run("float", func(t *testing.T) {
		out = 0
		err := Float64(3.14159, &out)
		req.NoError(err)
		req.InDelta(3.14159, out, 0.00001)
	})

	t.Run("int", func(t *testing.T) {
		out = 0
		err := Float64(42, &out)
		req.NoError(err)
		req.Equal(42.0, out)
	})

	t.Run("string", func(t *testing.T) {
		out = 0
		err := Float64("2.718", &out)
		req.NoError(err)
		req.InDelta(2.718, out, 0.001)
	})

	t.Run("nil", func(t *testing.T) {
		out = 999
		err := Float64(nil, &out)
		req.NoError(err)
		req.Equal(0.0, out)
	})

	t.Run("invalid string", func(t *testing.T) {
		out = 0
		err := Float64("not-a-number", &out)
		req.Error(err)
	})
}

func TestInt(t *testing.T) {
	req := require.New(t)

	var out int

	t.Run("int", func(t *testing.T) {
		out = 0
		err := Int(42, &out)
		req.NoError(err)
		req.Equal(42, out)
	})

	t.Run("int64", func(t *testing.T) {
		out = 0
		err := Int(int64(-100), &out)
		req.NoError(err)
		req.Equal(-100, out)
	})

	t.Run("string", func(t *testing.T) {
		out = 0
		err := Int("99", &out)
		req.NoError(err)
		req.Equal(99, out)
	})

	t.Run("float", func(t *testing.T) {
		out = 0
		err := Int(3.7, &out)
		req.NoError(err)
		req.Equal(3, out)
	})

	t.Run("nil", func(t *testing.T) {
		out = 999
		err := Int(nil, &out)
		req.NoError(err)
		req.Equal(0, out)
	})

	t.Run("invalid string", func(t *testing.T) {
		out = 0
		err := Int("abc", &out)
		req.Error(err)
	})
}

func TestUint(t *testing.T) {
	req := require.New(t)

	var out uint

	t.Run("uint", func(t *testing.T) {
		out = 0
		err := Uint(42, &out)
		req.NoError(err)
		req.Equal(uint(42), out)
	})

	t.Run("int64", func(t *testing.T) {
		out = 0
		err := Uint(int64(100), &out)
		req.NoError(err)
		req.Equal(uint(100), out)
	})

	t.Run("string", func(t *testing.T) {
		out = 0
		err := Uint("99", &out)
		req.NoError(err)
		req.Equal(uint(99), out)
	})

	t.Run("nil", func(t *testing.T) {
		out = 999
		err := Uint(nil, &out)
		req.NoError(err)
		req.Equal(uint(0), out)
	})

	t.Run("negative string", func(t *testing.T) {
		out = 0
		err := Uint("-42", &out)
		req.Error(err)
	})
}

func TestToInt64E(t *testing.T) {
	req := require.New(t)

	t.Run("int", func(t *testing.T) {
		v, err := ToInt64E(int(42))
		req.NoError(err)
		req.Equal(int64(42), v)
	})

	t.Run("int64", func(t *testing.T) {
		v, err := ToInt64E(int64(-100))
		req.NoError(err)
		req.Equal(int64(-100), v)
	})

	t.Run("int32", func(t *testing.T) {
		v, err := ToInt64E(int32(50))
		req.NoError(err)
		req.Equal(int64(50), v)
	})

	t.Run("int16", func(t *testing.T) {
		v, err := ToInt64E(int16(25))
		req.NoError(err)
		req.Equal(int64(25), v)
	})

	t.Run("int8", func(t *testing.T) {
		v, err := ToInt64E(int8(10))
		req.NoError(err)
		req.Equal(int64(10), v)
	})

	t.Run("uint", func(t *testing.T) {
		v, err := ToInt64E(uint(42))
		req.NoError(err)
		req.Equal(int64(42), v)
	})

	t.Run("uint64", func(t *testing.T) {
		v, err := ToInt64E(uint64(100))
		req.NoError(err)
		req.Equal(int64(100), v)
	})

	t.Run("uint32", func(t *testing.T) {
		v, err := ToInt64E(uint32(75))
		req.NoError(err)
		req.Equal(int64(75), v)
	})

	t.Run("uint16", func(t *testing.T) {
		v, err := ToInt64E(uint16(30))
		req.NoError(err)
		req.Equal(int64(30), v)
	})

	t.Run("uint8", func(t *testing.T) {
		v, err := ToInt64E(uint8(15))
		req.NoError(err)
		req.Equal(int64(15), v)
	})

	t.Run("float64", func(t *testing.T) {
		v, err := ToInt64E(float64(3.7))
		req.NoError(err)
		req.Equal(int64(3), v)
	})

	t.Run("float32", func(t *testing.T) {
		v, err := ToInt64E(float32(2.9))
		req.NoError(err)
		req.Equal(int64(2), v)
	})

	t.Run("string decimal", func(t *testing.T) {
		v, err := ToInt64E("42")
		req.NoError(err)
		req.Equal(int64(42), v)
	})

	t.Run("string hex", func(t *testing.T) {
		v, err := ToInt64E("0xFF")
		req.NoError(err)
		req.Equal(int64(255), v)
	})

	t.Run("string octal", func(t *testing.T) {
		v, err := ToInt64E("0755")
		req.NoError(err)
		req.Equal(int64(493), v)
	})

	t.Run("string float", func(t *testing.T) {
		v, err := ToInt64E("3.14")
		req.NoError(err)
		req.Equal(int64(3), v)
	})

	t.Run("bool true", func(t *testing.T) {
		v, err := ToInt64E(true)
		req.NoError(err)
		req.Equal(int64(1), v)
	})

	t.Run("bool false", func(t *testing.T) {
		v, err := ToInt64E(false)
		req.NoError(err)
		req.Equal(int64(0), v)
	})

	t.Run("nil", func(t *testing.T) {
		v, err := ToInt64E(nil)
		req.NoError(err)
		req.Equal(int64(0), v)
	})

	t.Run("unsupported type", func(t *testing.T) {
		v, err := ToInt64E(struct{ foo string }{foo: "bar"})
		req.Error(err)
		req.Equal(int64(0), v)
	})

	t.Run("pointer to int", func(t *testing.T) {
		val := int(42)
		v, err := ToInt64E(&val)
		req.NoError(err)
		req.Equal(int64(42), v)
	})
}

func TestTimePtr(t *testing.T) {
	req := require.New(t)

	t.Run("valid time string", func(t *testing.T) {
		var out *time.Time
		err := TimePtr("2006-01-02T15:04:05Z", &out)
		req.NoError(err)
		req.NotNil(out)
	})

	t.Run("nil input", func(t *testing.T) {
		var out *time.Time
		err := TimePtr(nil, &out)
		req.NoError(err)
		req.Nil(out)
	})

	t.Run("invalid time string", func(t *testing.T) {
		var out *time.Time
		err := TimePtr("not-a-time", &out)
		req.Error(err)
		req.Nil(out)
	})
}

func TestMeta(t *testing.T) {
	req := require.New(t)

	t.Run("map with nested", func(t *testing.T) {
		target := make(map[string]any)
		err := Meta([]byte(`{"a":{"b":"c"},"d":[1,2,3]}`), &target)
		req.NoError(err)
		req.Len(target, 2)
	})

	t.Run("json.RawMessage", func(t *testing.T) {
		target := make(map[string]any)
		err := Meta(json.RawMessage(`{"x":1}`), &target)
		req.NoError(err)
		req.Equal(1.0, target["x"])
	})

	t.Run("map[string]any copy", func(t *testing.T) {
		src := map[string]any{"a": "b"}
		target := make(map[string]any)
		err := Meta(src, &target)
		req.NoError(err)
		req.Equal(src, target)
	})
}
