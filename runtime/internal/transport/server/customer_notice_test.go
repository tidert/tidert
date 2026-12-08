package server

import "testing"

func TestCustomerNotice_EachLinkStandsAloneOnItsLine(t *testing.T) {
	for in, want := range map[string]string{
		"Acme : votre rendez-vous est confirmé. Détails ici : https://app.example.com/rdv/dg95":                 "Acme : votre rendez-vous est confirmé. Détails ici :\nhttps://app.example.com/rdv/dg95",
		"Votre demande D-000006 est traitée. Merci ! Le compte rendu : https://app.example.com/r/R-8GHC?k=84ae": "Votre demande D-000006 est traitée. Merci ! Le compte rendu :\nhttps://app.example.com/r/R-8GHC?k=84ae",
		"Lien : https://a.b/c\nEt https://d.e/f fin":                                                            "Lien :\nhttps://a.b/c\nEt\nhttps://d.e/f fin",
		"Votre rendez-vous est demain à 10 h. Pensez à apporter vos documents.":                                 "Votre rendez-vous est demain à 10 h. Pensez à apporter vos documents.",
	} {
		if got := noticeText(in); got != want {
			t.Fatalf("%q\n got %q\nwant %q", in, got, want)
		}
	}
}
