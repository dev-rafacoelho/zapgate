package wa

import "testing"

func TestToJID(t *testing.T) {
	cases := []struct {
		in, want string
		ok       bool
	}{
		{"5511999999999", "5511999999999@s.whatsapp.net", true},
		{"+55 (11) 99999-9999", "5511999999999@s.whatsapp.net", true},
		{"5511999999999@s.whatsapp.net", "5511999999999@s.whatsapp.net", true},
		{"120363@g.us", "120363@g.us", true},
		{"", "", false},
		{"abc", "", false},
		{"1234567", "", false},
		{"12345678", "12345678@s.whatsapp.net", true},
	}
	for _, c := range cases {
		jid, err := ToJID(c.in)
		if c.ok && (err != nil || jid.String() != c.want) {
			t.Fatalf("ToJID(%q) = %v, %v; want %s", c.in, jid, err, c.want)
		}
		if !c.ok && err == nil {
			t.Fatalf("ToJID(%q) should fail", c.in)
		}
	}
}

func TestHasEnoughDigits(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"", false},
		{"abc", false},
		{"!!!", false},
		{"1234567", false},
		{"12345678", true},
		{"+55 (11) 99999-9999", true},
	}
	for _, c := range cases {
		if got := hasEnoughDigits(c.in); got != c.want {
			t.Fatalf("hasEnoughDigits(%q) = %v; want %v", c.in, got, c.want)
		}
	}
}

func TestToE164(t *testing.T) {
	cases := []struct{ in, want string }{
		{"66997249228", "+66997249228"},
		{"+55 (11) 99999-9999", "+5511999999999"},
		{"5566997249228", "+5566997249228"},
		{"", "+"},
	}
	for _, c := range cases {
		if got := toE164(c.in); got != c.want {
			t.Fatalf("toE164(%q) = %q; want %q", c.in, got, c.want)
		}
	}
}
