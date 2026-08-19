package wa

import (
	"context"
	"errors"
	"testing"

	"go.mau.fi/whatsmeow/types"
)

// fakeLIDs implementa lidForPN com um mapa fixo PN→LID.
type fakeLIDs struct {
	pairs map[string]types.JID
	err   error
}

func (f *fakeLIDs) GetLIDForPN(_ context.Context, pn types.JID) (types.JID, error) {
	if f.err != nil {
		return types.EmptyJID, f.err
	}
	return f.pairs[pn.String()], nil
}

func TestChatLabelPatchJIDTraduzPNParaLID(t *testing.T) {
	pn := types.NewJID("5566999562005", types.DefaultUserServer)
	lid := types.NewJID("123456789012345", types.HiddenUserServer)
	lids := &fakeLIDs{pairs: map[string]types.JID{pn.String(): lid}}
	got := chatLabelPatchJID(context.Background(), lids, pn)
	if got != lid {
		t.Fatalf("esperava LID %s, veio %s", lid, got)
	}
}

func TestChatLabelPatchJIDSemParFicaNoPN(t *testing.T) {
	pn := types.NewJID("5566999562005", types.DefaultUserServer)
	got := chatLabelPatchJID(context.Background(), &fakeLIDs{pairs: map[string]types.JID{}}, pn)
	if got != pn {
		t.Fatalf("sem par no lidmap deveria manter o PN, veio %s", got)
	}
}

func TestChatLabelPatchJIDErroDoStoreFicaNoPN(t *testing.T) {
	pn := types.NewJID("5566999562005", types.DefaultUserServer)
	got := chatLabelPatchJID(context.Background(), &fakeLIDs{err: errors.New("boom")}, pn)
	if got != pn {
		t.Fatalf("erro no lidmap deveria manter o PN, veio %s", got)
	}
}

func TestChatLabelPatchJIDNaoMexeEmLIDNemGrupo(t *testing.T) {
	lid := types.NewJID("123456789012345", types.HiddenUserServer)
	group := types.NewJID("120363000000000000", types.GroupServer)
	lids := &fakeLIDs{pairs: map[string]types.JID{}}
	if got := chatLabelPatchJID(context.Background(), lids, lid); got != lid {
		t.Fatalf("JID @lid deveria passar intocado, veio %s", got)
	}
	if got := chatLabelPatchJID(context.Background(), lids, group); got != group {
		t.Fatalf("JID de grupo deveria passar intocado, veio %s", got)
	}
}
