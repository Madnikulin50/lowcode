// Порт test_okn_autonomy.geometry_execution: полный takeoff через три роли —
// reader предлагает контур, программа меряет, reviewer подтверждает,
// предварительное количество заполняется без смены source facts.
package three_test

import (
	"fmt"
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/prep"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/three"
)

// vectorTakeoffPDF — PDF с калибровочными линиями и прямоугольником 1м x 0.5м.
func vectorTakeoffPDF() []byte {
	sx := 10 * .0254 / 72
	content := fmt.Sprintf(`1 w
30 460 m %.4f 460 l S
30 465 m 30 455 l S
%.4f 465 m %.4f 455 l S
20 420 m 20 %.4f l S
15 420 m 25 420 l S
15 %.4f m 25 %.4f l S
50 %.4f %.4f %.4f re S
BT /F1 12 Tf 30 480 Td (Scale 1:10) Tj ET
BT /F1 12 Tf 30 440 Td (1000) Tj ET
BT /F1 12 Tf 30 250 Td (500) Tj ET
`, 30+1/sx, 30+1/sx, 30+1/sx, 420-.5/sx, 420-.5/sx, 420-.5/sx, 500-100-.5/sx, 1/sx, .5/sx)
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 500 500] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		"",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	out := []byte("%PDF-1.4\n")
	offsets := []int{0}
	for i := range objects {
		n := i + 1
		offsets = append(offsets, len(out))
		out = append(out, fmt.Sprintf("%d 0 obj\n", n)...)
		if n == 4 {
			out = append(out, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content)...)
		} else {
			out = append(out, objects[i]...)
		}
		out = append(out, "\nendobj\n"...)
	}
	xref := len(out)
	out = append(out, fmt.Sprintf("xref\n0 %d\n", len(objects)+1)...)
	out = append(out, "0000000000 65535 f \n"...)
	for _, off := range offsets[1:] {
		out = append(out, fmt.Sprintf("%010d 00000 n \n", off)...)
	}
	out = append(out, fmt.Sprintf("trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)...)
	return out
}

func runTakeoff(t *testing.T) (pyx.M, []pyx.M) {
	raw := vectorTakeoffPDF()
	dir := t.TempDir()
	local := dir + "/drawing.pdf"
	if err := writeFile(local, raw); err != nil {
		t.Fatal(err)
	}
	originals := []prep.Original{{ID: "f", Path: "drawing.pdf", LocalPath: local, Size: int64(len(raw)), SHA256: prep.Digest(raw)}}
	prepared, blobs, err := prep.Prepare(originals, prep.Options{Limits: prep.DefaultLimits(), UseOcr: false})
	if err != nil || prepared["status"] != "prepared" {
		t.Fatalf("prepare: %v status=%v", err, prepared["status"])
	}
	prepared["inputSha256"] = canonjson.MustSha256(prepared)
	m := threeManifest(t, prepared, len(raw))
	m["oknAutonomyPolicy"] = pyx.DeepCopy(three.AutonomyPolicy)
	q := newMemoryQueue(prepared, blobs)
	var requests []pyx.M
	transport := syntheticTransport(t, &requests, func(packet, wire pyx.M) {
		out := pyx.GetM(wire, "outputs")
		switch pyx.GetS(packet, "role") {
		case "reader":
			ref := pyx.GetL(packet, "scopePages")[0].(pyx.M)
			out["entities"] = append(pyx.GetL(out, "entities"), pyx.M{"id": "scope", "kind": "work_scope",
				"name": "Synthetic independent selected surface", "unit": "м²", "values": pyx.L{},
				"sourceRefs": pyx.L{ref}, "note": "", "sourceName": nil})
			out["measurementPlans"] = pyx.L{pyx.M{"id": "takeoff", "name": "Synthetic selected work surface",
				"fileId": pyx.Get(ref, "fileId"), "page": pyx.Get(ref, "page"), "entityId": "scope",
				"surfaceId": "surface-A", "operationKeys": pyx.L{"tile"}, "measureKind": "horizontal_projection",
				"pathIndices": pyx.L{int64(6)}, "cutoutPathIndices": pyx.L{},
				"calibration": pyx.M{"scaleCaption": "1:10", "scaleDenominator": int64(10),
					"anchors": pyx.L{
						pyx.M{"axis": "x", "literal": "1000", "unit": "mm", "baselinePath": int64(0), "guidePaths": pyx.L{int64(1), int64(2)}},
						pyx.M{"axis": "y", "literal": "500", "unit": "mm", "baselinePath": int64(3), "guidePaths": pyx.L{int64(4), int64(5)}},
					}},
				"reason": "Selected synthetic work surface", "limitation": "Preliminary"}}
		case "composer":
			var scope pyx.M
			for _, e := range pyx.GetL(pyx.GetM(packet, "data"), "entities") {
				if pyx.GetS(e.(pyx.M), "kind") == "work_scope" {
					scope = e.(pyx.M)
				}
			}
			if scope == nil {
				t.Error("work_scope entity missing in composer data")
				return
			}
			rows := pyx.GetL(out, "rows")
			row := rows[0].(pyx.M)
			row["objectId"] = pyx.Get(scope, "id")
			row["operationKey"] = "tile"
			row["entityIds"] = pyx.L{pyx.Get(scope, "id")}
			row["sourceRefs"] = pyx.Get(scope, "sourceRefs")
			row["technologyBasis"] = pyx.Get(scope, "sourceRefs")
			for _, v := range pyx.GetL(row, "inputs") {
				vm := v.(pyx.M)
				vm["valueSource"] = "unknown"
				vm["entityId"] = nil
				vm["field"] = nil
			}
			out["rows"] = pyx.L{row}
		case "reviewer":
			out["questionChecks"] = pyx.L{}
			checks := pyx.L{}
			for _, mAny := range pyx.GetL(pyx.GetM(packet, "data"), "autonomousMeasurements") {
				mm := mAny.(pyx.M)
				checks = append(checks, pyx.M{"measurementId": pyx.Get(mm, "id"), "verdict": "pass",
					"sourceRefs": pyx.Get(mm, "sourceRefs"),
					"reason":     "The selected contour and orthogonal dimensions belong to this exact work surface."})
			}
			out["measurementChecks"] = checks
		}
	})
	job := pyx.M{"id": "job"}
	outcome := three.Execute(q, job, m, prepared, three.ExecuteOptions{Transport: transport})
	return outcome, requests
}

func TestAutonomyTakeoffPipeline(t *testing.T) {
	outcome, requests := runTakeoff(t)
	result := pyx.GetM(outcome, "result")
	// Черновик с предварительным количеством: failures пусты, источники неизменны.
	if failures := pyx.GetL(pyx.GetM(result, "autonomousGeometry"), "failures"); len(failures) != 0 {
		t.Fatalf("failures=%v diagnostic=%v", failures, pyx.Get(outcome, "diagnostic"))
	}
	rows := pyx.GetL(result, "rows")
	if len(rows) != 1 {
		t.Fatalf("rows=%d", len(rows))
	}
	row := rows[0].(pyx.M)
	if pyx.Str(pyx.Get(row, "programCalculatedQuantity")) != "0.5" {
		t.Fatalf("programCalculatedQuantity=%v", pyx.Get(row, "programCalculatedQuantity"))
	}
	if pyx.Get(row, "quantity") != nil || pyx.GetS(row, "status") != "preliminary" {
		t.Fatalf("row=%v", row)
	}
	if pyx.GetS(row, "autonomousMeasurementId") != "p0001:takeoff" {
		t.Fatalf("autonomousMeasurementId=%v", pyx.Get(row, "autonomousMeasurementId"))
	}
	geometry := pyx.GetM(result, "autonomousGeometry")
	if len(pyx.GetL(geometry, "measurements")) != 1 || len(pyx.GetL(geometry, "applications")) != 1 {
		t.Fatalf("autonomousGeometry=%v", geometry)
	}
	if len(pyx.GetL(geometry, "evidence")) != 1 {
		t.Fatalf("evidence=%v", pyx.GetL(geometry, "evidence"))
	}
	if canonjson.MustCanonical(pyx.Get(result, "sourceFacts")) != canonjson.MustCanonical(pyx.Get(result, "effectiveFacts")) {
		t.Fatal("sourceFacts changed")
	}
	if len(requests) != 3 {
		t.Fatalf("requests=%d want 3", len(requests))
	}
}
