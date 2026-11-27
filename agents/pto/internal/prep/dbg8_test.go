package prep

import (
	"fmt"
	"testing"
)

func TestPrepDbg8(t *testing.T) {
	data := fixturePDF()
	a, _ := prepareFixture(t, data, "sheet.pdf")
	b, _ := prepareFixture(t, data, "sheet.pdf")
	for k := range a {
		if canon(a[k]) != canon(b[k]) {
			fmt.Println("DIFF:", k)
			if k == "pages" {
				pa := a[k].([]any)
				pb := b[k].([]any)
				for i := range pa {
					ma, mb := pa[i].(map[string]any), pb[i].(map[string]any)
					for kk := range ma {
						if canon(ma[kk]) != canon(mb[kk]) {
							fmt.Printf("  page%d %s: a=%v b=%v\n", i, kk, ma[kk], mb[kk])
						}
					}
				}
			} else {
				fmt.Printf("  a=%v\n  b=%v\n", a[k], b[k])
			}
		}
	}
}
