package three

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// journal_replay_test — офлайн-проверка сохранённых ответов модели.
//
// Фикстуры (testdata/journal/*.json) — реальные пары «контекст запроса +
// сырой ответ» из журнала прогонов. Тест гоняет тот же код, что и боевой
// путь (NormalizeWire: recovery + строгая валидация), и сверяет исход с
// ожиданием из manifest.json: "pass" либо код остановки. Новый класс
// ошибок модели превращается в фикстуру — и ловится здесь, а не ночным
// прогоном.

type journalFixture struct {
	Job      string         `json:"job"`
	Phase    string         `json:"phase"`
	Role     string         `json:"role"`
	Context  map[string]any `json:"context"`
	Wire     map[string]any `json:"wire"`
	Manifest map[string]any `json:"manifest"`
}

func journalExpect(t *testing.T, code string) string {
	t.Helper()
	if rb, ok := asRuleBlockCode(code); ok {
		return rb
	}
	return code
}

func asRuleBlockCode(code string) (string, bool) {
	if i := strings.Index(code, ":"); i > 0 {
		return code[:i], true
	}
	return code, code != ""
}

func TestJournalFixtures(t *testing.T) {
	dir := "testdata/journal"
	rawManifest, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Skipf("no journal fixtures: %v", err)
	}
	var expect map[string]string
	if err := json.Unmarshal(rawManifest, &expect); err != nil {
		t.Fatal(err)
	}
	for fn, want := range expect {
		fn, want := fn, want
		t.Run(strings.TrimSuffix(fn, ".json"), func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join(dir, fn))
			if err != nil {
				t.Fatal(err)
			}
			var fx journalFixture
			if err := json.Unmarshal(raw, &fx); err != nil {
				t.Fatal(err)
			}
			// Канонический разбор — как в боевом AcceptOutput.
			wireAny, err := canonjson.ParseCanonical(mustCanonical(t, fx.Wire))
			if err != nil {
				t.Fatal(err)
			}
			wire := wireAny.(pyx.M)
			ctxAny, err := canonjson.ParseCanonical(mustCanonical(t, fx.Context))
			if err != nil {
				t.Fatal(err)
			}
			ctx := ctxAny.(pyx.M)

			// validationContext — как в Call: data + область/оригиналы/снапшот.
			vctx := pyx.M{}
			if data, ok := ctx["data"].(pyx.M); ok {
				for k, v := range data {
					vctx[k] = v
				}
			}
			for _, k := range []string{"scopePages", "originalPages", "inputSnapshotSha256", "partId", "policy", "contractVersion"} {
				if v, ok := ctx[k]; ok {
					vctx[k] = v
				}
			}
			// knownPages в бою = все страницы подготовки (runner.Pages); в
			// фикстуре восстанавливаем обходом всех ссылок {fileId,page}
			// из контекста — для проверок валидатора (subset/∈) достаточно.
			known := pyx.L{}
			seenK := map[string]bool{}
			var walk func(v any)
			walk = func(v any) {
				switch t := v.(type) {
				case map[string]any:
					fid, hasF := t["fileId"].(string)
					pg, hasP := t["page"]
					if hasF && hasP {
						key := fid + ":" + pyx.Str(pg)
						if !seenK[key] {
							seenK[key] = true
							known = append(known, pyx.M{"fileId": fid, "page": pg, "region": nil})
						}
					}
					for _, x := range t {
						walk(x)
					}
				case []any:
					for _, x := range t {
						walk(x)
					}
				}
			}
			walk(ctx)
			vctx["knownPages"] = known
			// metrics.originalDelivery в бою несёт pagePdfSha256 доставленных
			// страниц — echo-recovery ищет в нём скопированные моделью хеши.
			delivery := pyx.L{}
			seenH := map[string]bool{}
			var walkH func(v any)
			walkH = func(v any) {
				switch t := v.(type) {
				case map[string]any:
					if h, ok := t["pagePdfSha256"].(string); ok && h != "" && !seenH[h] {
						seenH[h] = true
						delivery = append(delivery, pyx.M{"pagePdfSha256": h})
					}
					for _, x := range t {
						walkH(x)
					}
				case []any:
					for _, x := range t {
						walkH(x)
					}
				}
			}
			walkH(ctx)
			if pyx.Get(vctx, "findings") == nil {
				vctx["findings"] = pyx.Get(pyx.GetM(ctx, "data"), "findings")
			}
			ruleIDs := pyx.L{}
			for _, r := range pyx.GetL(ctx, "rules") {
				if rm, ok := r.(pyx.M); ok {
					ruleIDs = append(ruleIDs, pyx.Get(rm, "id"))
				}
			}
			vctx["requiredRuleIds"] = ruleIDs
			if pyx.Get(vctx, "partId") == nil {
				vctx["partId"] = pyx.Get(ctx, "partId")
			}

			metrics := pyx.M{"originalDelivery": delivery}
			code := func() (code string) {
				defer func() {
					if r := recover(); r != nil {
						if ce, ok := r.(*ContractError); ok {
							code = ce.Code
							return
						}
						if rb, ok := r.(*contracts.RuleBlock); ok {
							code = rb.Code
							return
						}
						if e, ok := r.(error); ok {
							code = e.Error()
							return
						}
						code = "panic"
					}
				}()
				var mf pyx.M
				if fx.Manifest != nil {
					if mAny, err := canonjson.ParseCanonical(mustCanonical(t, fx.Manifest)); err == nil {
						mf = mAny.(pyx.M)
					}
				}
				NormalizeWire(fx.Role, wire, vctx, nil, pyx.GetM(ctx, "data"), mf, metrics)
				return "pass"
			}()
			code = journalExpect(t, code)
			if code != want {
				t.Fatalf("ожидался %q, получен %q (job=%s phase=%s)", want, code, fx.Job, fx.Phase)
			}
		})
	}
}

func mustCanonical(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
