package language_test

import (
	"testing"

	"ua1.dev/uacheck/internal/language"
)

// Texts about which nothing is said, with a language that is declared for them.
func TestSilent(t *testing.T) {
	for _, tt := range []struct{ name, declared, text string }{
		{"too short", "en", "Mit freundlichen Grüßen"},
		{"company", "en", "Deutsche Gesellschaft für Internationale Zusammenarbeit GmbH, Dag-Hammarskjöld-Weg 1-5, 65760 Eschborn"},
		{"authority", "en", "Ministerio de Asuntos Económicos y Transformación Digital, Paseo de la Castellana 162, 28046 Madrid, España"},
		{"address", "sv", "Department of Health and Social Care, 39 Victoria Street, London SW1H 0EU, United Kingdom"},
		{"people", "en", "Ludwig van der Berg, María de los Ángeles García y Sánchez, Jean de la Fontaine, Sigrid och Per Nilsson"},
		{"people by letters", "en", "Александр Иванович Петров"},
		{"titles of works", "en", "Der Ring des Nibelungen, Die Zauberflöte, Così fan tutte, La clemenza di Tito, À la recherche du temps perdu"},
		{"German titles", "en", "Im Westen nichts Neues, Wie es euch gefällt, Was ihr wollt, Der Schimmelreiter"},
		{"Swedish titles", "en", "Män som hatar kvinnor, Flickan som lekte med elden, Luftslottet som sprängdes"},
		{"English titles", "sv", "The Lord of the Rings, Gone with the Wind, All Quiet on the Western Front, To Kill a Mockingbird"},
		{"cited book", "en", "Habermas, J. (1981). Theorie des kommunikativen Handelns. Band 1: Handlungsrationalität und gesellschaftliche Rationalisierung. Frankfurt am Main: Suhrkamp."},
		{"cited article", "en", "Müller, H.: Wie sich das Recht auf den Vertrag und seine Folgen auswirkt. In: Zeitschrift für Rechtspolitik 12 (2004), S. 12-15."},
		{"cited article in French", "sv", "Dupont, M. (2011). Ce que les enfants disent de leur école et de ceux qui sont dans la classe. Revue française de pédagogie, 174, 5-20."},
		{"cited English", "de", "Smith, J. (2010). What we know about how children learn and why it matters. Journal of Education 14(2), 33-41."},
		{"loan words", "de", "Das Team hat im Meeting das Update für den Online-Shop mit dem Product Owner besprochen und das Ticket geschlossen."},
		{"legal phrases", "en", "The rule of pacta sunt servanda applies mutatis mutandis, inter alia, to an agreement that is void ab initio."},
		{"code", "de", "if (value != null) { return new Map(this.get(value)); } else { throw new Error(\"not found\"); } for (int i = 0; i < n; i++)"},
		{"placeholder", "en", "Lorem ipsum dolor sit amet, consectetur adipiscing elit, sed do eiusmod tempor incididunt ut labore et dolore magna aliqua. Ut enim ad minim veniam, quis nostrud exercitation ullamco laboris nisi ut aliquip ex ea commodo consequat."},
		{"two languages", "en", "Please keep this letter with your documents. Bitte bewahren Sie diesen Brief mit Ihren Unterlagen auf, wenn Sie ihn noch brauchen."},
		{"quote in a sentence", "en", "The minister said \"das ist nicht der Weg, den wir gehen wollen\" when the reporters asked about the plan for the next year."},
		{"numbers", "en", "1 250,00 3 400,00 12,5 % 4 100 EUR 2024 2025 2026 kWh kr km"},
		{"products", "en", "iPhone 15 Pro Max, Galaxy Tab S9, Volvo XC60 Recharge, Husqvarna Automower 430X, Le Creuset, La Roche-Posay"},
		{"menu", "en", "Boeuf bourguignon, coq au vin, crème brûlée, tarte aux pommes, salade niçoise"},
		{"web addresses", "de", "https://www.example.com/what-is-the-best-way-to-do-this-with-your-own-files www.example.org/how-we-are-all-in-this"},
		{"unknown language", "fo", "Du kan si opp avtalen når som helst hvis du ikke lenger har bruk for tjenesten."},
		{"no language", "", "Du kan si opp avtalen når som helst hvis du ikke lenger har bruk for tjenesten."},
		{"formula letters", "en", "α β γ δ ε ζ η θ ι κ λ μ ν ξ ο π ρ σ τ υ φ χ ψ ω"},
	} {
		s := language.Read(tt.text)
		if other, sure, _ := s.Compare(tt.declared); sure {
			t.Errorf("%s: seems to be %s", tt.name, other.Name)
		}
	}
}
