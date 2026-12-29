package language_test

import (
	"slices"
	"strings"
	"testing"

	"ua1.dev/uacheck/internal/language"
)

// passages say about the same in every language. They were written for this test.
var passages = map[string]string{
	"en": "You can cancel the agreement at any time if you no longer need the service. We will send you a confirmation when we have received your letter, and you do not have to pay for the days after that.",
	"de": "Sie können den Vertrag jederzeit kündigen, wenn Sie die Leistung nicht mehr brauchen. Wir schicken Ihnen eine Bestätigung, sobald wir Ihren Brief erhalten haben, und für die Tage danach müssen Sie nichts bezahlen.",
	"nl": "U kunt de overeenkomst op elk moment opzeggen als u de dienst niet meer nodig hebt. Wij sturen u een bevestiging wanneer wij uw brief hebben ontvangen, en voor de dagen daarna hoeft u niet te betalen.",
	"af": "Jy kan die ooreenkoms enige tyd kanselleer as jy nie meer die diens nodig het nie. Ons sal vir jou 'n bevestiging stuur wanneer ons jou brief ontvang het, en jy hoef nie vir die dae daarna te betaal nie.",
	"fr": "Vous pouvez résilier le contrat à tout moment si vous n'avez plus besoin du service. Nous vous enverrons une confirmation dès que nous aurons reçu votre lettre, et vous ne devez rien payer pour les jours qui suivent.",
	"es": "Usted puede cancelar el contrato en cualquier momento si ya no necesita el servicio. Le enviaremos una confirmación cuando hayamos recibido su carta, y no tiene que pagar por los días que siguen.",
	"pt": "Pode cancelar o contrato a qualquer momento se já não precisar do serviço. Enviamos uma confirmação quando tivermos recebido a sua carta, e não tem de pagar pelos dias que se seguem, mesmo que seja mais tarde.",
	"gl": "Pode cancelar o contrato en calquera momento se xa non precisa o servizo. Enviarémoslle unha confirmación cando recibamos a súa carta, e non ten que pagar polos días que seguen, aínda que sexa máis tarde.",
	"ca": "Podeu cancel·lar el contracte en qualsevol moment si ja no necessiteu el servei. Us enviarem una confirmació quan hàgim rebut la vostra carta, i no heu de pagar res pels dies que segueixen, però només amb aquesta condició.",
	"it": "Potete disdire il contratto in qualsiasi momento se non avete più bisogno del servizio. Vi invieremo una conferma quando avremo ricevuto la vostra lettera, e non dovete pagare nulla per i giorni che seguono.",
	"ro": "Puteți rezilia contractul în orice moment dacă nu mai aveți nevoie de serviciu. Vă vom trimite o confirmare după ce am primit scrisoarea, iar pentru zilele care urmează nu trebuie să plătiți nimic.",
	"sv": "Du kan säga upp avtalet när som helst om du inte längre behöver tjänsten. Vi skickar en bekräftelse till dig när vi har fått ditt brev, och du behöver inte betala för dagarna efter det.",
	"da": "Du kan opsige aftalen når som helst, hvis du ikke længere har brug for tjenesten. Vi sender dig en bekræftelse, når vi har modtaget dit brev, og du skal ikke betale for dagene efter det.",
	"nb": "Du kan si opp avtalen når som helst hvis du ikke lenger har bruk for tjenesten. Vi sender deg en bekreftelse når vi har mottatt brevet ditt, og du må ikke betale noe for dagene etter det.",
	"nn": "Du kan seie opp avtalen når som helst dersom du ikkje lenger treng tenesta. Vi sender deg ei stadfesting når vi har fått brevet ditt, og du treng ikkje betale noko for dagane etter det.",
	"is": "Þú getur sagt samningnum upp hvenær sem er ef þú þarft ekki lengur á þjónustunni að halda. Við sendum þér staðfestingu þegar við höfum fengið bréfið, og þú þarft ekki að borga fyrir dagana eftir það.",
	"fi": "Voit irtisanoa sopimuksen milloin tahansa, jos et enää tarvitse palvelua. Me lähetämme vahvistuksen, kun olemme saaneet kirjeen, eikä sinun tarvitse maksaa niistä päivistä, jotka tulevat sen jälkeen.",
	"et": "Te võite lepingu igal ajal üles öelda, kui te teenust enam ei vaja. Me saadame teile kinnituse, kui oleme kirja kätte saanud, ja te ei pea maksma nende päevade eest, mis on pärast seda.",
	"lv": "Jūs varat jebkurā laikā izbeigt līgumu, ja pakalpojums jums vairs nav vajadzīgs. Mēs nosūtīsim jums apstiprinājumu, kad būsim saņēmuši jūsu vēstuli, un par dienām pēc tam nekas nav jāmaksā.",
	"lt": "Jūs galite bet kada nutraukti sutartį, jei paslauga jums nebėra reikalinga. Mes atsiųsime jums patvirtinimą, kai gausime jūsų laišką, ir už dienas po to jums nieko mokėti nereikia.",
	"pl": "Umowę można wypowiedzieć w każdej chwili, jeśli usługa nie jest już potrzebna. Wyślemy do pana potwierdzenie, gdy otrzymamy list, i nie trzeba płacić za dni, które są po tym terminie.",
	"cs": "Smlouvu můžete vypovědět kdykoli, pokud již službu nepotřebujete. Pošleme vám potvrzení, jakmile dostaneme váš dopis, a za dny, které následují, nemusíte platit nic, protože to není nutné.",
	"sk": "Zmluvu môžete vypovedať kedykoľvek, ak už službu nepotrebujete. Pošleme vám potvrdenie, keď dostaneme váš list, a za dni, ktoré nasledujú, nemusíte platiť nič, pretože to nie je potrebné.",
	"hr": "Ugovor možete otkazati u svakom trenutku ako vam usluga više nije potrebna. Poslat ćemo vam potvrdu kada primimo vaše pismo, a za dane koji slijede ne morate ništa platiti jer to nije potrebno.",
	"sl": "Pogodbo lahko odpoveste kadar koli, če storitve ne potrebujete več. Ko bomo prejeli vaše pismo, vam bomo poslali potrdilo, in za dneve, ki sledijo, ne plačate ničesar, ker to ni potrebno.",
	"hu": "Ön bármikor felmondhatja a szerződést, ha már nincs szüksége a szolgáltatásra. Mi egy igazolást küldünk, amint a levél megérkezett, és az azt követő napokért nem kell fizetni, mert ez nem szükséges.",
	"tr": "Hizmete daha fazla ihtiyacınız yoksa sözleşmeyi her zaman feshedebilirsiniz. Mektubunuz bize ulaştıktan sonra size bir onay göndeririz ve bundan sonraki günler için ödeme yapmanız gerekli değil.",
	"sq": "Ju mund ta anuloni kontratën në çdo kohë nëse nuk ju duhet më shërbimi. Ne do të dërgojmë një konfirmim kur të kemi marrë letrën tuaj, dhe për ditët që vijnë pas kësaj nuk duhet të paguani.",
	"ga": "Is féidir leat an conradh a chur ar ceal ag am ar bith mura bhfuil an tseirbhís uait níos mó. Cuirfimid dearbhú chugat nuair a gheobhaimid do litir, agus ní gá duit íoc as na laethanta ina dhiaidh sin.",
	"cy": "Gallwch ganslo'r cytundeb ar unrhyw adeg os nad oes angen y gwasanaeth arnoch mwyach. Byddwn yn anfon cadarnhad atoch pan fydd eich llythyr wedi cyrraedd, ac nid oes rhaid i chi dalu am y dyddiau wedi hyn.",
	"ru": "Вы можете расторгнуть договор в любое время, если услуга вам больше не нужна. Мы отправим вам подтверждение, когда получим ваше письмо, и за дни после этого платить не нужно.",
	"uk": "Ви можете розірвати договір у будь-який час, якщо послуга вам більше не потрібна. Ми надішлемо вам підтвердження, коли отримаємо ваш лист, і за дні після цього платити не потрібно.",
	"bg": "Можете да прекратите договора по всяко време, ако вече не се нуждаете от услугата. Ще ви изпратим потвърждение, когато получим вашето писмо, и за дните след това не трябва да плащате.",
	"mk": "Можете да го раскинете договорот во секое време, ако веќе не ви треба услугата. Ќе ви испратиме потврда кога ќе го добиеме вашето писмо, и за деновите по тоа не треба да плаќате.",
	"sr": "Уговор можете отказати у сваком тренутку ако вам услуга више није потребна. Послаћемо вам потврду када примимо ваше писмо, а за дане који следе не морате ништа да платите јер то није потребно.",
	"el": "Μπορείτε να ακυρώσετε τη σύμβαση ανά πάσα στιγμή, αν δεν χρειάζεστε πια την υπηρεσία. Θα σας στείλουμε μια επιβεβαίωση όταν λάβουμε την επιστολή σας, και για τις ημέρες μετά δεν πρέπει να πληρώσετε.",
	"se": "Don sáhtát loahpahit soahpamuša goas beare, jus it šat dárbbaš bálvalusa. Mii sáddet dutnje duođaštusa go mii leat ožžon du reivve, ja don it dárbbaš máksit daid beivviid ovddas mat leat dan maŋŋil.",
	"ja": "サービスが不要になった場合は、いつでも契約を解約することができます。お手紙を受け取りましたら確認書をお送りします。",
	"zh": "如果您不再需要该服务，您可以随时取消合同。我们收到您的来信后会给您发送确认函，此后的日子您无需付款。",
	"ko": "서비스가 더 이상 필요하지 않으면 언제든지 계약을 해지할 수 있습니다. 편지를 받으면 확인서를 보내 드립니다.",
	"ar": "يمكنك إلغاء العقد في أي وقت إذا لم تعد بحاجة إلى الخدمة. سنرسل لك تأكيدا عندما نستلم رسالتك ولا يتعين عليك الدفع مقابل الأيام التالية.",
	"he": "אתה יכול לבטל את החוזה בכל עת אם אינך זקוק עוד לשירות. נשלח לך אישור כאשר נקבל את מכתבך, ואינך צריך לשלם עבור הימים שלאחר מכן.",
	"th": "คุณสามารถยกเลิกสัญญาได้ตลอดเวลาหากคุณไม่ต้องการใช้บริการอีกต่อไป เราจะส่งคำยืนยันให้คุณ",
	"hi": "यदि आपको सेवा की आवश्यकता नहीं है तो आप किसी भी समय अनुबंध रद्द कर सकते हैं। आपका पत्र मिलने पर हम आपको पुष्टि भेजेंगे।",
}

// alike has the languages that are not told apart.
var alike = [][]string{{"nb", "nn", "da"}, {"cs", "sk"}, {"gl", "pt"}, {"nl", "af"}, {"hr", "sr"}}

func TestEveryPairOfLanguages(t *testing.T) {
	near := func(a, b string) bool {
		return a == b || slices.ContainsFunc(alike, func(group []string) bool { return slices.Contains(group, a) && slices.Contains(group, b) })
	}
	missed, pairs := 0, 0
	for written, text := range passages {
		sample := language.Read(text)
		for declared := range passages {
			other, sure, _ := sample.Compare(declared)
			if near(written, declared) {
				if sure && written != "sr" { // which has other letters than Croatian here
					t.Errorf("text in %s, declared %s: seems to be %s", written, declared, other.Name())
				}
				continue
			}
			pairs++
			if !sure {
				missed++
				t.Logf("text in %s, declared %s: not found", written, declared)
			} else if !strings.Contains(other.Name(), language.Name(written)) && !strings.Contains(language.Name(written), other.Name()) && !strings.HasPrefix(other.Name(), "a language with") {
				t.Errorf("text in %s, declared %s: seems to be %s", written, declared, other.Name())
			}
		}
	}
	t.Logf("%d of %d pairs missed", missed, pairs)
}

// Passages are about one mistake when they may be in the same language, and known in the same way.
func TestPassagesInOneLanguage(t *testing.T) {
	read := func(text string) language.Other {
		s := language.Read(text)
		other, sure, _ := s.Compare("en")
		if !sure {
			t.Fatalf("not sure about %q", text)
		}
		return other
	}
	const letters = "Бланк, приложение, подпись заявителя, печать организации, номер договора, дата"
	for _, tt := range []struct{ one, two, want string }{
		{passages["uk"], letters, ""},
		{letters, letters, "a language with Cyrillic letters"},
		{passages["ru"], passages["uk"], ""},
		{"Vi har ikke modtaget dit brev, og hvis du ikke har andet at sige, bliver sagen behandlet af os.", "Vi har ikke mottatt brevet ditt, og hvis du ikke har noe annet å si, blir saken behandlet av oss.", ""},
		{passages["nb"], passages["nn"], "Norwegian"},
		{passages["ja"], passages["zh"], ""},
		{passages["de"], letters, ""},
	} {
		both, same := read(tt.one).And(read(tt.two))
		if same != (tt.want != "") || same && both.Name() != tt.want {
			t.Errorf("%.20s, %.20s: got %s, %v, want %q", tt.one, tt.two, both.Name(), same, tt.want)
		}
	}
}
