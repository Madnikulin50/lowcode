package three

import (
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

func TestMergeReadingsSameFileSheetMetadataNotConflict(t *testing.T) {
	mkDoc := func(fileID, typ, rev string, current, readable bool, page int64) pyx.M {
		return pyx.M{"id": "doc1", "fileId": fileID, "type": typ, "revision": rev,
			"isCurrent": current, "readable": readable, "description": "doc",
			"sourceRefs": pyx.L{pyx.M{"fileId": fileID, "page": page, "region": nil}}}
	}
	state := MergeReadings([][2]any{
		{"p0001", pyx.M{"documents": pyx.L{mkDoc("f1", "specification", "1", false, false, 1)}}},
		{"p0002", pyx.M{"documents": pyx.L{mkDoc("f1", "design", "19-08/2026 ПД", true, true, 2)}}},
		{"p0003", pyx.M{"documents": pyx.L{mkDoc("f1", "design", "19-08/2026 ПД", true, true, 3)}}},
		{"p0004", pyx.M{"documents": pyx.L{mkDoc("f1", "survey", ",", true, true, 4)}}},
	}, nil)
	docs := pyx.GetL(state, "documents")
	if len(docs) != 1 {
		t.Fatalf("docs = %d, want 1", len(docs))
	}
	dm := docs[0].(pyx.M)
	if len(pyx.GetL(dm, "conflictingReadings")) != 0 {
		t.Fatalf("same-file sheet metadata must not conflict: %v", dm["conflictingReadings"])
	}
	if pyx.GetS(dm, "type") != "design" || pyx.GetS(dm, "revision") != "19-08/2026 ПД" ||
		!pyx.GetB(dm, "isCurrent") || !pyx.GetB(dm, "readable") {
		t.Fatalf("unexpected merged doc: %v", dm)
	}

	conflicted := MergeReadings([][2]any{
		{"p0001", pyx.M{"documents": pyx.L{mkDoc("f1", "design", "ПД", true, true, 1)}}},
		{"p0002", pyx.M{"documents": pyx.L{mkDoc("f2", "design", "ПД", true, true, 1)}}},
	}, nil)
	if len(pyx.GetL(pyx.GetL(conflicted, "documents")[0].(pyx.M), "conflictingReadings")) == 0 {
		t.Fatal("different fileIds under one document id must conflict")
	}
}

func TestComposerGroupsScopeContext(t *testing.T) {
	data := pyx.M{
		"assignmentFacts": pyx.L{
			pyx.M{"work": "w1", "object": "o1", "statement": "w1 — 1 м²", "sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": int64(10)}}},
			pyx.M{"work": "w2", "object": "o2", "statement": "w2 — 2 м²", "sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": int64(20)}}},
			pyx.M{"work": "w3", "object": "o3", "statement": "w3 — 3 м²", "sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": int64(30)}}},
			pyx.M{"work": "w4", "object": "o4", "statement": "w4 — 4 м²", "sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": int64(40)}}},
			pyx.M{"work": "w5", "object": "o5", "statement": "w5 — 5 м²", "sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": int64(50)}}},
			pyx.M{"work": "w6", "object": "o6", "statement": "w6 — 6 м²", "sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": int64(60)}}},
			pyx.M{"work": "w7", "object": "o7", "statement": "w7 — 7 м²", "sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": int64(70)}}},
			pyx.M{"work": "w8", "object": "o8", "statement": "w8 — 8 м²", "sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": int64(80)}}},
			pyx.M{"work": "w9", "object": "o9", "statement": "w9 — 9 м²", "sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": int64(90)}}},
		},
		"entities": pyx.L{},
		"coverage": pyx.L{
			pyx.M{"fileId": "f1", "page": int64(10), "status": "read"},
			pyx.M{"fileId": "f1", "page": int64(20), "status": "read"},
			pyx.M{"fileId": "f1", "page": int64(90), "status": "read"},
		},
		"documents": pyx.L{
			pyx.M{"id": "d1", "fileId": "f1", "conflictingReadings": pyx.L{pyx.M{"x": 1}},
				"sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": int64(10), "region": nil}, pyx.M{"fileId": "f1", "page": int64(90), "region": nil}}},
		},
		"pdComments": pyx.L{
			pyx.M{"id": "c1", "sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": int64(10), "region": nil}}},
			pyx.M{"id": "c2", "sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": int64(90), "region": nil}}},
		},
		"unknowns": pyx.L{
			pyx.M{"id": "u1", "objectId": "other", "checkedSourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": int64(10), "region": nil}}},
			pyx.M{"id": "u2", "objectId": "other", "checkedSourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": int64(90), "region": nil}}},
		},
	}
	groups := composerGroups(data)
	if len(groups) != 2 {
		t.Fatalf("groups = %d, want 2", len(groups))
	}
	g1 := pyx.GetM(groups[0], "data")
	if len(pyx.GetL(g1, "coverage")) != 2 || len(pyx.GetL(g1, "pdComments")) != 1 || len(pyx.GetL(g1, "unknowns")) != 1 {
		t.Fatalf("group 1 context not scoped: cov=%v pd=%v unk=%v", g1["coverage"], g1["pdComments"], g1["unknowns"])
	}
	doc := pyx.GetL(g1, "documents")[0].(pyx.M)
	if pyx.Has(doc, "conflictingReadings") || len(pyx.GetL(doc, "sourceRefs")) != 1 {
		t.Fatalf("group 1 document not compacted: %v", doc)
	}
	g2 := pyx.GetM(groups[1], "data")
	if len(pyx.GetL(g2, "coverage")) != 1 || len(pyx.GetL(g2, "pdComments")) != 1 || len(pyx.GetL(g2, "unknowns")) != 1 {
		t.Fatalf("group 2 context not scoped: cov=%v pd=%v unk=%v", g2["coverage"], g2["pdComments"], g2["unknowns"])
	}
}
