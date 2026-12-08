package backend

import (
	"testing"
	"time"
)

func TestParseGoogleAccountLine(t *testing.T) {
	email, pwd, totp, rec, ok := ParseGoogleAccountLine("testuser@gmail.com|MyPass123|jbsw y3dp ehpk 3pxp|rec@outlook.com")
	if !ok {
		t.Fatalf("expected ParseGoogleAccountLine to succeed")
	}
	if email != "testuser@gmail.com" || pwd != "MyPass123" || totp != "JBSWY3DPEHPK3PXP" || rec != "rec@outlook.com" {
		t.Fatalf("unexpected parsed fields: email=%q pwd=%q totp=%q rec=%q", email, pwd, totp, rec)
	}

	email2, pwd2, totp2, _, ok2 := ParseGoogleAccountLine("prefixonly")
	if !ok2 || email2 != "prefixonly@gmail.com" || pwd2 != "" || totp2 != "" {
		t.Fatalf("unexpected prefix parse: ok=%v email=%q", ok2, email2)
	}
}

func TestComputeGoogleTOTP(t *testing.T) {
	code, rem := ComputeGoogleTOTP("JBSWY3DPEHPK3PXP", time.Unix(1700000000, 0))
	if len(code) != 6 {
		t.Fatalf("expected 6-digit TOTP code, got %q", code)
	}
	if rem < 1 || rem > 30 {
		t.Fatalf("expected remaining seconds in 1..30, got %d", rem)
	}
}
