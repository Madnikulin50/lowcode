package xlsx

import (
	"os"
	"testing"
)

func TestReadSheetsZhuk(t *testing.T) {
	raw, err := os.ReadFile("/home/maxim/.kimi-code/sessions/wd_lowcode_c6939a633dd3/session_9fd32dbe-6e32-41d7-9ba8-9bda11489d62/attachments/f_aac9f506-35d6-4bb7-9778-49025015f268-ЛСР_1_+_ВОР_+_картограммы_ред_9_—_Жуковского_8с3_2_1.xlsx")
	if err != nil {
		t.Skip(err)
	}
	sheets, err := ReadSheets(raw)
	if err != nil {
		t.Fatal(err)
	}
	for name, sh := range sheets {
		t.Logf("sheet %q: %d rows", name, len(sh))
	}
	vor := sheets["ВОР"]
	if len(vor) == 0 {
		t.Fatal("ВОР sheet empty")
	}
	t.Logf("ВОР row 13: %+v", vor[13])
	for r := 0; r < 5; r++ {
		t.Logf("Картограммы row %d: %+v", r, sheets["Картограммы дефектов"][r])
	}
}
