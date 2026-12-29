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
		{"country codes", "fr", "DE AT CH NL BE FR IT ES PT UK US"},
		{"country codes with others", "de", "AT BE BG CH CY CZ DE DK EE ES FI FR HR HU IE IS IT LI LT LU LV MT NL NO PL PT RO SE SI SK UK"},
		{"country codes in a heading", "fr", "PAYS DE LIVRAISON : AT BE CH DE FR IT US"},
		{"states", "sv", "US IN OR ME HI MA MD MS OH LA DE MO NE NY PA CA"},
		{"standards", "fr", "DIN EN ISO 9001 / DIN EN ISO 14001 / DIN EN ISO 45001"},
		{"short words in capitals", "de", "IT-Sicherheit, IT-Service, IT-Support, IT-Management, NO, IN, US, AT, OR"},
		{"Japanese names", "en", "山田太郎　佐藤健一　鈴木一郎　田中太郎　高橋健太"},
		{"Japanese university", "en", "東京大学大学院工学系研究科社会基盤学専攻"},
		{"Russian names", "en", "Иван Иванов, Пётр Сидоров, Анна Смирнова, Мария Попова, Николай Иванов"},
		{"two foreign languages", "nb", "Está bajo la supervisión de la autoridad y no se ha registrado ningún caso / it is under the supervision of the authority and there have been no cases"},
		{"two foreign scripts", "nb", "The goods have been made in the country and were not treated / Товары были произведены в стране и не были обработаны после этого"},
		{"formula letters", "en", "α β γ δ ε ζ η θ ι κ λ μ ν ξ ο π ρ σ τ υ φ χ ψ ω"},
	} {
		s := language.Read(tt.text)
		if other, sure, _ := s.Compare(tt.declared); sure {
			t.Errorf("%s: seems to be %s", tt.name, other.Name())
		}
	}
}

// Texts in capitals are texts too, and a sentence in Chinese characters is one, but it may be in any
// language that uses them.
func TestFoundByLetters(t *testing.T) {
	for _, tt := range []struct{ declared, text, want string }{
		{"de", "PLEASE SEND US YOUR LETTER WHEN YOU HAVE MOVED AND WE WILL TELL THEM WHAT THEY SHOULD PAY", "English"},
		{"eng", "Sie finden hier alles, was wir mit Ihnen vereinbart haben, wenn Sie noch eine Frage haben.", "German"},
		{"en", "如果您不再需要该服务，您可以随时取消合同。我们收到您的来信后会给您发送确认函。", "a language with Chinese characters"},
	} {
		s := language.Read(tt.text)
		if other, sure, _ := s.Compare(tt.declared); !sure || other.Name() != tt.want {
			t.Errorf("declared %s: got %q, %v, want %s", tt.declared, other.Name(), sure, tt.want)
		}
	}
}
