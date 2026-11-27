package checkkit

import (
	"strings"
	"testing"
)

func TestMSSQLVerifyScript(t *testing.T) {
	s := MSSQLVerifyScript("db.bak")
	if !strings.Contains(s, "RESTORE VERIFYONLY") || !strings.Contains(s, "/d/'db.bak'") {
		t.Fatalf("script: %s", s)
	}
	if !strings.Contains(s, "MSSQL_SA_PASSWORD") && !strings.Contains(s, "ACCEPT_EULA") {
		t.Fatalf("eula/sa env expected in caller")
	}
}

func TestElasticVerifyScript(t *testing.T) {
	s := ElasticVerifyScript("repo1", "idx1")
	for _, want := range []string{"_snapshot/", "'repo1'", "_restore", "'idx1'", "_count"} {
		if !strings.Contains(s, want) {
			t.Fatalf("script missing %q: %s", want, s)
		}
	}
}

func TestQemuBuildArgsIsolation(t *testing.T) {
	v := &VMSandbox{MemoryMB: 2048, SMP: 2, EnableKVM: true}
	args := v.BuildArgs("/d/vm.qcow2", "qcow2", "/tmp/serial.log")
	joined := strings.Join(args, " ")
	for _, want := range []string{"-nic none", "-display none", "-snapshot", "-enable-kvm", "file=/d/vm.qcow2,format=qcow2", "file:/tmp/serial.log"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("args missing %q: %s", want, joined)
		}
	}
	if strings.Contains(joined, "user netdev") || strings.Contains(joined, "-net nic") {
		t.Fatalf("network device leaked: %s", joined)
	}
}

func TestQemuArgsNoKVM(t *testing.T) {
	v := &VMSandbox{}
	args := strings.Join(v.BuildArgs("vm.raw", "raw", "s.log"), " ")
	if !strings.Contains(args, "-cpu max") || strings.Contains(args, "-enable-kvm") {
		t.Fatalf("tcg mode: %s", args)
	}
}

func TestIsVzdumpArchive(t *testing.T) {
	for _, n := range []string{"vzdump-qemu-100.vma.gz", "vzdump-qemu-100.vma.zst", "vzdump-100.tar.gz"} {
		if !IsVzdumpArchive(n) {
			t.Fatalf("%s must be vzdump", n)
		}
	}
	if IsVzdumpArchive("snap-docs.tar.gz") {
		t.Fatal("plain archive must not be vzdump")
	}
}

func TestImageFormat(t *testing.T) {
	cases := map[string]string{
		"disk.qcow2": "qcow2", "d.raw": "raw", "w.vmdk": "vmdk",
		"w.vhdx": "vhd", "x.txt": "",
	}
	for name, want := range cases {
		if got := imageFormat(name); got != want {
			t.Fatalf("%s: got %q want %q", name, got, want)
		}
	}
}
