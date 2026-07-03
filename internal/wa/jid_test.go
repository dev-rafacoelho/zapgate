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
