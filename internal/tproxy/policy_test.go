package tproxy

import "testing"

func TestFreshPolicy(t *testing.T) {
	good := []byte(`[{"priority":0,"table":"local"},{"priority":4200,"fwmark":"0x40000000","fwmask":"0x40000000","table":20435},{"priority":5210,"fwmark":"0x80000","fwmask":"0xff0000","table":"main"},{"priority":32766,"table":"main"}]`)
	routes := []byte(`[{"dst":"default","dev":"eth0","gateway":"192.168.1.1"},{"dst":"local","table":20435}]`)
	if e := CheckFreshPolicy(good, routes); e != nil {
		t.Fatal(e)
	}
	for _, bad := range []string{`null`, `[{}]`, `[{"priority":4201,"table":"main"}]`, `[{"priority":5000,"table":20436}]`, `[{"priority":5000,"fwmark":"0x10000000","fwmask":"0x10000000","table":"main"}]`, `[{"priority":5000,"fwmark":"bad"}]`} {
		if e := CheckFreshPolicy([]byte(bad), routes); e == nil {
			t.Fatal("allowed occupied rules", bad)
		}
	}
	for _, bad := range []string{`null`, `[{"dst":"default","table":20436}]`, `[{"dst":"default","table":"20436"}]`} {
		if e := CheckFreshPolicy(good, []byte(bad)); e == nil {
			t.Fatal("allowed occupied routes", bad)
		}
	}
}
