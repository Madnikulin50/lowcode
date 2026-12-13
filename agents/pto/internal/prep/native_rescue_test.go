package prep

import (
	"strings"
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

func TestDropGarbledNativeLinesKeepsNumericTokens(t *testing.T) {
	native := pyx.L{
		pyx.M{"id": "n0", "text": "1.1 Устройство свай \uFFFDС15-35Т6", "tokens": pyx.L{}},
		pyx.M{"id": "n1", "text": "шт. т м3 50 230,00 93,0 В грунтах I группы 65,12 м3", "tokens": pyx.L{
			pyx.M{"id": "n1:0", "literal": "50", "unit": nil},
			pyx.M{"id": "n1:3", "literal": "65,12", "unit": "м3"},
		}},
	}
	clean := dropGarbledNativeLines(native)
	if len(clean) != 1 || pyx.GetS(clean[0].(pyx.M), "id") != "n1" {
		t.Fatalf("expected only clean numeric line, got %v", clean)
	}

	bigText := strings.Repeat("Чистый текст страницы из подготовки документа. ", 120)
	page := pyx.M{
		"prepText":    bigText,
		"nativeLines": clean,
		"ocrLines":    pyx.L{},
	}
	bounded := BoundedPage(page, "f1", 9, 24000)
	if got := len(pyx.GetS(bounded, "prepText")); got != len(bigText) {
		t.Fatalf("prepText truncated unexpectedly: %d", got)
	}
	lines := pyx.GetL(bounded, "nativeLines")
	if len(lines) == 0 {
		t.Fatal("numeric nativeLines lost beside prepText")
	}
	toks := pyx.GetL(lines[0].(pyx.M), "tokens")
	if len(toks) != 2 {
		t.Fatalf("expected numeric tokens preserved, got %v", toks)
	}

	fullPage := pyx.M{
		"prepText":    strings.Repeat("а", 23500),
		"nativeLines": clean,
		"ocrLines":    pyx.L{},
	}
	fullBounded := BoundedPage(fullPage, "f1", 9, 24000)
	if got := len(pyx.GetL(fullBounded, "nativeLines")); got != 0 {
		t.Fatalf("expected nativeLines to yield to prepText within byteLimit, got %d", got)
	}
}
