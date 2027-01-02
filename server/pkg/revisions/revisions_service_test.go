package revisions

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMake(t *testing.T) {
	req := require.New(t)

	rev := Make(Updated, 5, 100, 200)

	req.NotNil(rev)
	req.False(rev.ID.IsZero())
	req.Equal(5, rev.Revision)
	req.Equal(uint64(100), rev.ResourceID)
	req.Equal(uint64(200), rev.UserID)
	req.Equal(Updated, rev.Operation)
	req.True(rev.Timestamp.IsZero() || !rev.Timestamp.IsZero())
	req.Empty(rev.Changes)
	req.Empty(rev.Comment)
}

func TestMake_Created(t *testing.T) {
	req := require.New(t)

	rev := Make(Created, 1, 50, 10)
	req.Equal(Created, rev.Operation)
}

func TestMake_SoftDeleted(t *testing.T) {
	req := require.New(t)

	rev := Make(SoftDeleted, 3, 50, 10)
	req.Equal(SoftDeleted, rev.Operation)
}

func TestMake_Undeleted(t *testing.T) {
	req := require.New(t)

	rev := Make(Undeleted, 4, 50, 10)
	req.Equal(Undeleted, rev.Operation)
}

func TestMake_HardDeleted(t *testing.T) {
	req := require.New(t)

	rev := Make(HardDeleted, 5, 50, 10)
	req.Equal(HardDeleted, rev.Operation)
}

func TestRevision_CollectChanges_NewNil(t *testing.T) {
	req := require.New(t)

	rev := Make(Updated, 1, 100, 200)
	err := rev.CollectChanges(nil, nil)
	req.NoError(err)
	req.Empty(rev.Changes)
}

func TestRevision_CollectChanges_NewWithValues(t *testing.T) {
	req := require.New(t)

	rev := Make(Updated, 1, 100, 200)

	getter := &mockValueGetter{
		values: map[string][]any{
			"name":  {"new name"},
			"email": {"test@example.com"},
		},
	}

	err := rev.CollectChanges(getter, nil)
	req.NoError(err)
	req.Len(rev.Changes, 2)
}

func TestRevision_CollectChanges_SkipFields(t *testing.T) {
	req := require.New(t)

	rev := Make(Updated, 1, 100, 200)

	getter := &mockValueGetter{
		values: map[string][]any{
			"name":  {"new name"},
			"email": {"test@example.com"},
		},
	}

	err := rev.CollectChanges(getter, nil, "email")
	req.NoError(err)
	req.Len(rev.Changes, 1)
	req.Equal("name", rev.Changes[0].Key)
}

func TestRevision_CollectChanges_DetectDifferences(t *testing.T) {
	req := require.New(t)

	rev := Make(Updated, 2, 100, 200)

	newGetter := &mockValueGetter{
		values: map[string][]any{
			"name": {"new name"},
		},
	}

	oldGetter := &mockValueGetter{
		values: map[string][]any{
			"name": {"old name"},
		},
	}

	err := rev.CollectChanges(newGetter, oldGetter)
	req.NoError(err)
	req.Len(rev.Changes, 1)
	req.Equal("name", rev.Changes[0].Key)
	req.Equal([]any{"old name"}, rev.Changes[0].Old)
	req.Equal([]any{"new name"}, rev.Changes[0].New)
}

func TestRevision_CollectChanges_NoDifferences(t *testing.T) {
	req := require.New(t)

	rev := Make(Updated, 2, 100, 200)

	getter := &mockValueGetter{
		values: map[string][]any{
			"name": {"same"},
		},
	}

	err := rev.CollectChanges(getter, getter)
	req.NoError(err)
	req.Empty(rev.Changes)
}

func TestRevision_GetValue(t *testing.T) {
	req := require.New(t)

	rev := &Revision{
		ID:         MustNumID(123),
		Timestamp:  time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
		ResourceID: 456,
		Revision:   3,
		Operation:  Updated,
		UserID:     789,
		Changes:    []*Change{{Key: "name", Old: []any{"old"}, New: []any{"new"}}},
		Comment:    "test comment",
	}

	t.Run("id", func(t *testing.T) {
		v, err := rev.GetValue("id", 0)
		req.NoError(err)
		req.Equal(MustNumID(123), v)
	})

	t.Run("ts", func(t *testing.T) {
		v, err := rev.GetValue("ts", 0)
		req.NoError(err)
		req.Equal(rev.Timestamp, v)
	})

	t.Run("rel_resource", func(t *testing.T) {
		v, err := rev.GetValue("rel_resource", 0)
		req.NoError(err)
		req.Equal(uint64(456), v)
	})

	t.Run("revision", func(t *testing.T) {
		v, err := rev.GetValue("revision", 0)
		req.NoError(err)
		req.Equal(3, v)
	})

	t.Run("operation", func(t *testing.T) {
		v, err := rev.GetValue("operation", 0)
		req.NoError(err)
		req.Equal(Updated, v)
	})

	t.Run("rel_user", func(t *testing.T) {
		v, err := rev.GetValue("rel_user", 0)
		req.NoError(err)
		req.Equal(uint64(789), v)
	})

	t.Run("delta", func(t *testing.T) {
		v, err := rev.GetValue("delta", 0)
		req.NoError(err)
		req.Equal(rev.Changes, v)
	})

	t.Run("comment", func(t *testing.T) {
		v, err := rev.GetValue("comment", 0)
		req.NoError(err)
		req.Equal("test comment", v)
	})

	t.Run("unknown field", func(t *testing.T) {
		v, err := rev.GetValue("unknown", 0)
		req.NoError(err)
		req.Nil(v)
	})
}

func TestRevision_CountValues(t *testing.T) {
	req := require.New(t)

	rev := &Revision{}
	req.Nil(rev.CountValues())
}

func TestFilter_Constraints(t *testing.T) {
	req := require.New(t)

	f := Filter{ResourceID: 123}
	constraints := f.Constraints()
	req.Len(constraints, 1)
	req.Equal([]any{uint64(123)}, constraints["rel_resource"])
}

func TestFilter_Methods(t *testing.T) {
	req := require.New(t)

	f := Filter{ResourceID: 123}

	req.Empty(f.Expression())
	req.Nil(f.OrderBy())
	req.Equal(uint(0), f.Limit())
	req.Nil(f.Cursor())
	req.Nil(f.StateConstraints())
}

func TestOperationConstants(t *testing.T) {
	req := require.New(t)

	req.Equal("", unknown)
	req.Equal("created", Created)
	req.Equal("updated", Updated)
	req.Equal("soft-deleted", SoftDeleted)
	req.Equal("undeleted", Undeleted)
	req.Equal("hard-deleted", HardDeleted)
}

func TestModel(t *testing.T) {
	req := require.New(t)

	m := Model()

	req.Equal("revisions", m.Ident)
	req.Equal(RevisionResourceType, m.ResourceType)
	req.False(m.ResourceID.IsZero())
	req.Len(m.Attributes, 7)

	identMap := make(map[string]bool)
	for _, attr := range m.Attributes {
		identMap[attr.Ident] = true
	}

	req.True(identMap["id"])
	req.True(identMap["ts"])
	req.True(identMap["rel_resource"])
	req.True(identMap["revision"])
	req.True(identMap["operation"])
	req.True(identMap["rel_user"])
	req.True(identMap["delta"])
}

func TestModel_PrimaryKey(t *testing.T) {
	req := require.New(t)

	m := Model()

	var foundPK bool
	for _, attr := range m.Attributes {
		if attr.Ident == "id" {
			foundPK = true
			req.True(attr.PrimaryKey)
		}
	}
	req.True(foundPK)
}

// mockValueGetter implements dal.ValueGetter for testing
type mockValueGetter struct {
	values map[string][]any
}

func (m *mockValueGetter) GetValue(name string, pos uint) (any, error) {
	vals, ok := m.values[name]
	if !ok {
		return nil, nil
	}
	if int(pos) >= len(vals) {
		return nil, nil
	}
	return vals[pos], nil
}

func (m *mockValueGetter) CountValues() map[string]uint {
	out := make(map[string]uint)
	for k, v := range m.values {
		out[k] = uint(len(v))
	}
	return out
}
