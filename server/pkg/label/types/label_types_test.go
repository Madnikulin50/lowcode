package types

import (
	"database/sql/driver"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLabelValue_Equal(t *testing.T) {
	req := require.New(t)

	t.Run("both empty", func(t *testing.T) {
		req.True(LabelValue{}.Equal(LabelValue{}))
	})

	t.Run("same single value", func(t *testing.T) {
		req.True(LabelValue{Val: "foo"}.Equal(LabelValue{Val: "foo"}))
	})

	t.Run("different single value", func(t *testing.T) {
		req.False(LabelValue{Val: "foo"}.Equal(LabelValue{Val: "bar"}))
	})

	t.Run("same multi values", func(t *testing.T) {
		req.True(
			LabelValue{Values: []string{"a", "b"}}.Equal(LabelValue{Values: []string{"a", "b"}}),
		)
	})

	t.Run("different multi values", func(t *testing.T) {
		req.False(
			LabelValue{Values: []string{"a", "b"}}.Equal(LabelValue{Values: []string{"a", "c"}}),
		)
	})

	t.Run("different length multi values", func(t *testing.T) {
		req.False(
			LabelValue{Values: []string{"a", "b"}}.Equal(LabelValue{Values: []string{"a"}}),
		)
	})

	t.Run("single vs multi", func(t *testing.T) {
		req.False(LabelValue{Val: "foo"}.Equal(LabelValue{Values: []string{"foo"}}))
	})

	t.Run("empty vs multi", func(t *testing.T) {
		req.True(LabelValue{}.Equal(LabelValue{Values: []string{}}))
	})

	t.Run("empty vs single", func(t *testing.T) {
		req.False(LabelValue{}.Equal(LabelValue{Val: "foo"}))
	})
}

func TestLabelValue_MarshalJSON(t *testing.T) {
	req := require.New(t)

	t.Run("single value", func(t *testing.T) {
		data, err := json.Marshal(LabelValue{Val: "hello"})
		req.NoError(err)
		req.Equal(`"hello"`, string(data))
	})

	t.Run("multi value", func(t *testing.T) {
		data, err := json.Marshal(LabelValue{Values: []string{"a", "b"}})
		req.NoError(err)
		req.Equal(`["a","b"]`, string(data))
	})

	t.Run("empty", func(t *testing.T) {
		data, err := json.Marshal(LabelValue{})
		req.NoError(err)
		req.Equal(`""`, string(data))
	})
}

func TestLabelValue_UnmarshalJSON(t *testing.T) {
	req := require.New(t)

	t.Run("string value", func(t *testing.T) {
		var lv LabelValue
		err := json.Unmarshal([]byte(`"hello"`), &lv)
		req.NoError(err)
		req.Equal("hello", lv.Val)
		req.Nil(lv.Values)
	})

	t.Run("array value", func(t *testing.T) {
		var lv LabelValue
		err := json.Unmarshal([]byte(`["a","b","c"]`), &lv)
		req.NoError(err)
		req.Equal("", lv.Val)
		req.Equal([]string{"a", "b", "c"}, lv.Values)
	})

	t.Run("object with value", func(t *testing.T) {
		var lv LabelValue
		err := json.Unmarshal([]byte(`{"value":"test"}`), &lv)
		req.NoError(err)
		req.Equal("test", lv.Val)
	})

	t.Run("object with values", func(t *testing.T) {
		var lv LabelValue
		err := json.Unmarshal([]byte(`{"values":["x","y"]}`), &lv)
		req.NoError(err)
		req.Equal([]string{"x", "y"}, lv.Values)
	})

	t.Run("object with both", func(t *testing.T) {
		var lv LabelValue
		err := json.Unmarshal([]byte(`{"value":"v","values":["a"]}`), &lv)
		req.NoError(err)
		req.Equal("v", lv.Val)
		req.Equal([]string{"a"}, lv.Values)
	})

	t.Run("empty object", func(t *testing.T) {
		var lv LabelValue
		err := json.Unmarshal([]byte(`{}`), &lv)
		req.NoError(err)
	})

	t.Run("null", func(t *testing.T) {
		var lv LabelValue
		err := json.Unmarshal([]byte(`null`), &lv)
		req.NoError(err)
	})
}

func TestLabelValue_Value(t *testing.T) {
	req := require.New(t)

	t.Run("single value", func(t *testing.T) {
		lv := LabelValue{Val: "test"}
		val, err := lv.Value()
		req.NoError(err)
		req.Equal(`{"value":"test"}`, string(val.([]byte)))
	})

	t.Run("multi value", func(t *testing.T) {
		lv := LabelValue{Values: []string{"a", "b"}}
		val, err := lv.Value()
		req.NoError(err)
		req.Equal(`{"values":["a","b"]}`, string(val.([]byte)))
	})

	t.Run("empty", func(t *testing.T) {
		lv := LabelValue{}
		val, err := lv.Value()
		req.NoError(err)
		req.Equal(`{"value":""}`, string(val.([]byte)))
	})
}

func TestLabelValue_Scan(t *testing.T) {
	req := require.New(t)

	t.Run("valid JSON", func(t *testing.T) {
		var lv LabelValue
		err := lv.Scan(`"hello"`)
		req.NoError(err)
		req.Equal("hello", lv.Val)
	})

	t.Run("valid JSON array", func(t *testing.T) {
		var lv LabelValue
		err := lv.Scan(`["a","b"]`)
		req.NoError(err)
		req.Equal([]string{"a", "b"}, lv.Values)
	})

	t.Run("nil source", func(t *testing.T) {
		var lv LabelValue
		err := lv.Scan(nil)
		req.NoError(err)
	})
}

func TestLabelValue_DriverValue(t *testing.T) {
	req := require.New(t)

	t.Run("single value", func(t *testing.T) {
		lv := LabelValue{Val: "test"}
		val, err := lv.Value()
		req.NoError(err)
		req.IsType(driver.Value(nil), val)
	})

	t.Run("multi value", func(t *testing.T) {
		lv := LabelValue{Values: []string{"a", "b"}}
		val, err := lv.Value()
		req.NoError(err)
		req.IsType(driver.Value(nil), val)
	})
}

func TestLabelSet_FilterByResource(t *testing.T) {
	req := require.New(t)

	set := LabelSet{
		{Kind: "test", ResourceID: 1, Name: "a", Value: LabelValue{Val: "1"}},
		{Kind: "test", ResourceID: 2, Name: "b", Value: LabelValue{Val: "2"}},
		{Kind: "other", ResourceID: 1, Name: "c", Value: LabelValue{Val: "3"}},
		{Kind: "test", ResourceID: 1, Name: "d", Value: LabelValue{Val: "4"}},
	}

	t.Run("matching resource", func(t *testing.T) {
		result := set.FilterByResource("test", 1)
		req.Len(result, 2)
		req.Equal("1", result["a"].Val)
		req.Equal("4", result["d"].Val)
	})

	t.Run("non-matching resource", func(t *testing.T) {
		result := set.FilterByResource("test", 999)
		req.Empty(result)
	})

	t.Run("non-matching kind", func(t *testing.T) {
		result := set.FilterByResource("other", 1)
		req.Empty(result)
	})

	t.Run("empty set", func(t *testing.T) {
		result := LabelSet{}.FilterByResource("test", 1)
		req.Empty(result)
	})
}

func TestLabelSet_ResourceIDs(t *testing.T) {
	req := require.New(t)

	set := LabelSet{
		{ResourceID: 10},
		{ResourceID: 20},
		{ResourceID: 30},
	}

	ids := set.ResourceIDs()
	req.Len(ids, 3)
	req.Equal([]uint64{10, 20, 30}, ids)
}

func TestLabelSet_Walk(t *testing.T) {
	req := require.New(t)

	set := LabelSet{
		{Name: "a"},
		{Name: "b"},
		{Name: "c"},
	}

	count := 0
	err := set.Walk(func(l *Label) error {
		count++
		return nil
	})
	req.NoError(err)
	req.Equal(3, count)
}

func TestLabelSet_Filter(t *testing.T) {
	req := require.New(t)

	set := LabelSet{
		{Name: "a"},
		{Name: "b"},
		{Name: "c"},
	}

	t.Run("filter keep all", func(t *testing.T) {
		result, err := set.Filter(func(l *Label) (bool, error) {
			return true, nil
		})
		req.NoError(err)
		req.Len(result, 3)
	})

	t.Run("filter keep none", func(t *testing.T) {
		result, err := set.Filter(func(l *Label) (bool, error) {
			return false, nil
		})
		req.NoError(err)
		req.Empty(result)
	})

	t.Run("filter keep some", func(t *testing.T) {
		result, err := set.Filter(func(l *Label) (bool, error) {
			return l.Name == "b", nil
		})
		req.NoError(err)
		req.Len(result, 1)
		req.Equal("b", result[0].Name)
	})

	t.Run("filter error", func(t *testing.T) {
		_, err := set.Filter(func(l *Label) (bool, error) {
			return false, require.Error
		})
		req.Error(err)
	})
}

func TestLabelResourceType(t *testing.T) {
	req := require.New(t)
	req.Equal("corteza::generic:label", LabelResourceType)
}
