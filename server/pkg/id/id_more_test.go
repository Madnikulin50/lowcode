package id

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestString(t *testing.T) {
	req := require.New(t)

	req.Equal("0", String(0))
	req.Equal("42", String(42))
	req.Equal("18446744073709551615", String(18446744073709551615))
}

func TestStrings(t *testing.T) {
	req := require.New(t)

	req.Equal([]string{"1", "2", "3"}, Strings(1, 2, 3))
	req.Equal([]string{"0"}, Strings(0))
	req.Equal([]string{}, Strings())
}

func TestUint(t *testing.T) {
	req := require.New(t)

	req.Equal(uint64(42), Uint("42"))
	req.Equal(uint64(0), Uint(""))
	req.Equal(uint64(0), Uint("invalid"))
	req.Equal(uint64(18446744073709551615), Uint("18446744073709551615"))
}

func TestUints(t *testing.T) {
	req := require.New(t)

	req.Equal([]uint64{1, 2, 3}, Uints("1", "2", "3"))
	req.Equal([]uint64{0}, Uints("0"))
	req.Equal([]uint64{}, Uints())
}

func TestMustNumID(t *testing.T) {
	req := require.New(t)

	id := MustNumID(42)
	req.Equal(uint64(42), id.Number())
	req.False(id.IsZero())
}

func TestMustStrID(t *testing.T) {
	req := require.New(t)

	id := MustStrID("test-id")
	req.Equal("test-id", id.String())
	req.False(id.IsZero())
}

func TestID_Value(t *testing.T) {
	req := require.New(t)

	t.Run("numeric ID", func(t *testing.T) {
		id, _ := NumID(42)
		req.Equal(`"42"`, id.Value())
	})

	t.Run("string ID", func(t *testing.T) {
		id, _ := StrID("my-id")
		req.Equal(`"my-id"`, id.Value())
	})

	t.Run("zero ID", func(t *testing.T) {
		var id ID
		req.Equal(`"0"`, id.Value())
	})
}

func TestID_String(t *testing.T) {
	req := require.New(t)

	t.Run("numeric ID", func(t *testing.T) {
		id, _ := NumID(42)
		req.Equal("", id.String())
	})

	t.Run("string ID", func(t *testing.T) {
		id, _ := StrID("my-id")
		req.Equal("my-id", id.String())
	})

	t.Run("zero ID", func(t *testing.T) {
		var id ID
		req.Equal("", id.String())
	})
}

func TestID_IsZero(t *testing.T) {
	req := require.New(t)

	t.Run("zero ID", func(t *testing.T) {
		var id ID
		req.True(id.IsZero())
	})

	t.Run("numeric ID", func(t *testing.T) {
		id, _ := NumID(42)
		req.False(id.IsZero())
	})

	t.Run("string ID", func(t *testing.T) {
		id, _ := StrID("test")
		req.False(id.IsZero())
	})
}

func TestID_Equal(t *testing.T) {
	req := require.New(t)

	id1, _ := NumID(42)
	id2, _ := NumID(42)
	id3, _ := NumID(43)

	req.True(id1.Equal(id2))
	req.False(id1.Equal(id3))
}

func TestStringifySlice(t *testing.T) {
	req := require.New(t)

	ids := []ID{
		MustNumID(1),
		MustNumID(2),
		MustStrID("a"),
	}

	result := StringifySlice(ids...)
	req.Equal([]string{`"1"`, `"2"`, `"a"`}, result)
}

func TestParseID(t *testing.T) {
	req := require.New(t)

	t.Run("valid numeric", func(t *testing.T) {
		id, err := ParseID("12345")
		req.NoError(err)
		req.Equal(uint64(12345), id.Number())
	})

	t.Run("valid string", func(t *testing.T) {
		id, err := ParseID("my-resource")
		req.NoError(err)
		req.Equal("my-resource", id.String())
	})

	t.Run("empty string", func(t *testing.T) {
		id, err := ParseID("")
		req.NoError(err)
		req.True(id.IsZero())
	})

	t.Run("UUID", func(t *testing.T) {
		id, err := ParseID("019864d2-3d93-7a86-9012-ec15f6358ab0")
		req.NoError(err)
		req.Equal("019864d2-3d93-7a86-9012-ec15f6358ab0", id.String())
	})
}

func TestParseIDs(t *testing.T) {
	req := require.New(t)

	t.Run("valid IDs", func(t *testing.T) {
		ids, err := ParseIDs([]string{"1", "2", "3"})
		req.NoError(err)
		req.Len(ids, 3)
		req.Equal(uint64(1), ids[0].Number())
		req.Equal(uint64(2), ids[1].Number())
		req.Equal(uint64(3), ids[2].Number())
	})

	t.Run("mixed IDs", func(t *testing.T) {
		ids, err := ParseIDs([]string{"123", "my-id"})
		req.NoError(err)
		req.Len(ids, 2)
	})

	t.Run("empty slice", func(t *testing.T) {
		ids, err := ParseIDs([]string{})
		req.NoError(err)
		req.Empty(ids)
	})

	t.Run("invalid ID", func(t *testing.T) {
		_, err := ParseIDs([]string{"this-is-a-very-long-identifier-that-exceeds-the-maximum-allowed-length"})
		req.Error(err)
	})
}

func TestID_Number(t *testing.T) {
	req := require.New(t)

	id, _ := NumID(999)
	req.Equal(uint64(999), id.Number())

	// String ID returns 0 for Number()
	id2, _ := StrID("test")
	req.Equal(uint64(0), id2.Number())
}
