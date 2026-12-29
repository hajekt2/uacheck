package language

import (
	"slices"
	"strings"
	"unicode"
)

type wordList struct{ tags, name, common string }

// words has the common short words of each language: articles, pronouns, prepositions, conjunctions,
// auxiliary verbs and the like. They were written for uacheck by hand and come from no list. What is
// said with such words hardly depends on the subject, and names and loan words are not among them.
//
// A word may stand in any number of lists. It says nothing then about which of these languages a
// text is in. So a word that is common in two languages belongs in both lists, and a word that is
// missing in one of them is worse than one that is missing in both. Words of one letter do not count.
//
// The first tag is that of the language. The others are those of languages that are too much like
// it: a text in it is never reported when one of them is declared.
var words = []wordList{
	{"en", "English", `
		the of and to in is that it for on with as was be by at this are or from an not have has had were which their
		they we you your our his her its he she him them will would can could may might must shall should been being if
		when where who whom what how why all any each every no nor other some such than then there these those into only
		under over after before between through during within without about against also both but because until while
		upon more most many much own same so too very do does did done me my us out up per here down off again further
		once whether however therefore either neither am man men made make one two please unless above below via first
		last yes yours ours theirs itself myself yourself himself herself themselves having cannot`},
	{"de", "German", `
		der die das und in den von zu mit sich des auf für ist im dem nicht ein eine als auch es an werden aus er hat
		dass sie nach wird bei einer um am sind noch wie einem über einen so zum war haben nur oder aber vor zur bis
		mehr durch man sein wurde sei kann gegen vom können schon wenn habe seine ihre dann unter wir soll ich eines
		jahr zwei diese dieser wieder keine seiner worden will zwischen immer was sagte gibt alle ihr ihrer ihren ihnen
		dieses diesem diesen jeder jede sowie sofern falls ob bzw ohne muss müssen darf dürfen sollte wurden waren hatte
		wäre würde uns unsere unser mich mir dir dich kein deren dessen welche welcher beim damit dabei hier während
		wegen bereits ab je jedoch soweit selbst dafür anderen andere anderer weitere gemäß ihrem ihres daher dazu pro
		via außer dort erst ganz jeweils du bist hast ja mein meine meinen meiner meinem dein deine deinen deiner deinem
		euch euer eure ihm ihn seid seinen seinem hätte hätten hatten würden könnte könnten sollten sollen wollen möchte
		möchten kannst musst darfst wirst wollte konnte konnten musste mussten habt hattest`},
	{"nl af", "Dutch", `
		de het een en van in is dat op te zijn met voor die niet aan er om ook als dan maar bij nog naar uit door over
		ze hij wordt worden werd heeft hebben had tot kan kunnen zal zullen moet moeten uw wij we ons onze ik je jij
		jouw hun haar of wat deze dit wel geen al meer onder tegen tussen na zonder tijdens binnen indien wanneer omdat
		zodat waar waarin waarbij hierbij daarbij daarvan hiervan echter alle elke elk andere mag mogen zich hem was
		waren zoals per bent hebt tenzij via alles alleen hierna daarna eerste vanaf hierdoor anders pas eerst steeds
		ieder iedere ja nee mij mijn jullie hen ben hadden kon konden zou zouden wil wilt willen kunt zult mocht moest
		moesten volgens`},
	{"af nl", "Afrikaans", `
		die en van het in is nie om te dat jou ons jy hierdie vir met word sal deur as wat ook aan op by of moet kan
		wees was daar uit na oor tot enige alle ander nog jul hulle sy haar hom ek my dit so dan maar indien geen slegs
		binne buite onder tussen voor hoe waar wanneer gebruik gedoen ja nee hy julle sou kon wil mag hê al anders per
		via alles alleen tydens omdat sodat sonder volgens`},
	{"fr", "French", `
		le la les de des du un une et au aux en dans que qui est pour par sur pas ne ce se son sa ses plus avec il elle
		ils elles nous vous je on ou sont été cette ces mais comme leur leurs si tout tous toute toutes être avoir ont
		fait sans sous entre après avant pendant lors chez vers dont où aussi peut peuvent doit doivent sera seront
		était étaient même autre autres ainsi afin car donc notre nos votre vos lui qu selon jusqu lorsque avez êtes non
		hors soit chaque auprès depuis via très moins plusieurs cet celui celle ceux celles dès cela puis alors encore
		toujours aucun aucune ni étant oui moi toi te tu me ma mes ta tes mon ton eux suis es sommes aura auront aurait
		ai as avait avaient avons ayant serait seraient pouvez pouvons devez devons voulez veut peux dois bien deux
		quand`},
	{"es", "Spanish", `
		de la que el en los se del las un por con no una su para es al lo como más pero sus le ha me si sin sobre este
		ya entre cuando todo esta ser son dos también fue había era muy años hasta desde está mi porque qué sólo solo
		han yo hay vez puede pueden todos así nos ni parte tiene tienen él uno donde bien tiempo mismo ese ahora cada
		vida otro otros otra después te esto estos estas unos unas durante sido será serán debe deben usted ustedes
		nuestro nuestra cual cuales según ante mediante cualquier dicho dicha menos luego antes mucho esa dentro misma
		mismos están tener podemos podrá haber primera via siempre nada ninguna ningún tú tu tus mis nosotros nosotras
		vosotros ellos ellas ella os soy eres somos sois he has hemos haya hayan tengo tenemos tenía estoy estás estamos
		estaba estaban sería podría podrán deberá deberán quiere nuestros nuestras vuestro sí les toda todas segundo`},
	{"pt gl", "Portuguese", `
		de que do da em um para com não uma os no se na por mais as dos como mas foi ao ele das tem seu sua ou ser
		quando muito há nos já está eu também só pelo pela até isso ela entre era depois sem mesmo aos ter seus quem nas
		me esse eles estão você tinha foram essa num nem suas meu às minha têm numa pelos elas havia seja qual será nós
		lhe deles essas esses pelas este fosse dele são pode podem deve devem esta estes estas isto aquele durante sobre
		após cada outros outras qualquer onde via sempre nunca próprio própria mesma tu vocês meus minhas teu tua teus
		tuas nosso nossa nossos nossas sou és somos estou estamos estava estavam tenho temos tinham terá teve vai vou
		vamos sim seria poderá poderão deverá deverão devo posso podemos devemos vos lhes te desde menos antes sido
		mediante segundo nada dentro todo todos toda todas parte porque bem si`},
	{"gl pt", "Galician", `
		de que do da en un para con non unha os no se na por máis as dos como pero foi ao el das ten seu súa ou ser
		cando moi hai nos xa está eu tamén só polo pola ata iso ela entre era despois sen mesmo aos ter seus quen nas
		este esta estes estas foron pode poden debe deben sobre cada outros outras calquera onde segundo polos polas
		unhas uns súas son ti tu nós vós elas meu miña meus miñas teu túa noso nosa nosos nosas somos estou estamos teño
		temos tiña vai vou si poderá deberá podemos vostede che lles sempre nunca durante mesma mais me esa ese eses via
		desde menos antes sido mediante nada dentro todo todos toda todas parte porque ben`},
	{"ca", "Catalan", `
		de la el que en els les un una per amb no es del dels al als se si com més però és són ser ha han va seu seva
		seus seves aquest aquesta aquests aquestes ho li hi quan on també molt sense sobre entre fins des tot tots tota
		totes altres altre cada pot poden hem ens us sigui està estan segons durant mitjançant ja només perquè què qui
		cal nostre nostra vostre vostra pels pel jo tu ell ella nosaltres vosaltres ells elles meu meva meus meves teu
		teva nostres vostres sóc ets som sou estic estem tinc té tenim teniu tenen havia hagi seria serà seran sí podeu
		podrà heu has et em me te era dos menys part`},
	{"it", "Italian", `
		di il la che in per un del non sono da una con le si dei nel alla al della più come anche gli lo ma se ha questo
		questa questi queste loro suo sua suoi sue ai delle degli dal dalla dai dalle nella nelle nei negli sul sulla
		sulle sui essere stato stata stati state era erano può possono deve devono tra fra ogni tutti tutto tutte quando
		dove cui chi quale quali quello quella ed ad ne ci vi noi voi lei lui io mi ti sia siano viene vengono dopo
		prima senza secondo presso durante oppure nonché così già solo dell all nell sull dall hanno abbiamo via proprio
		propria stesso stessa mai sempre tu mio mia miei mie tuo tua tuoi tue nostro nostra nostri nostre vostro vostra
		vostri vostre sei siamo siete ho hai avete aveva avrà sarà saranno sarebbe posso possiamo potete potrà potranno
		dovrà dovranno dobbiamo dovete sì no tutta parte poi molto altro altra altri altre`},
	{"ro", "Romanian", `
		de și în la cu pe un din care nu este că se pentru sunt prin să mai ce dar sau al ale lui ei ca au fost fi are
		am această acest aceste acestor acestui acesta aceasta între după până fără către cel cea cei cele iar dacă când
		unde cum lor sa său sale săi nici doar toate toți orice fiecare poate pot trebuie va vor fie asupra conform
		potrivit privind dumneavoastră noastră nostru noi voi eu el ea unei unui unor într dintre si in sint şi tu îl îi
		îmi îți vă ne le ele meu mea mei mele tău ta tăi tale noștri noastre vostru ești suntem sunteți ai avem aveți
		avea avut era erau vei vom veți poți putem puteți da nouă vouă`},
	{"sv", "Swedish", `
		och att det som en på är av för med den till inte har de ett om men var jag sig från vi så kan han när då nu
		skulle hade eller där vad alla utan hon mot man bara vid under efter blir skall ska vill mycket denna detta
		dessa andra något någon några sedan bli blev även mellan genom över oss vår vårt våra dig du din ditt dina ni er
		ert era sin sitt sina hur vilket vilken vilka måste får inom samt enligt varje hos dess kunna vara varit finns
		ej mer än inget ingen inga deras honom henne mig ha ut här upp per två tre annat annan samma innan före både
		endast hela vissa övriga olika dock via få ja nej min mitt mina hennes haft hen ville fick bör borde fanns vore
		blivit mindre se dem hans denne`},
	{"da no nb nn", "Danish", `
		og at det er en til på som med for den de af har et om ikke der var han sig fra vi men jeg blev kan hun skal
		eller ved efter du man vil være hvis ud også havde så nu end over alle mod under mellem mere meget når kun ind
		blive bliver blevet mig os dig din dit dine sin sit sine hans hendes deres vores hvor hvad hvem hvilke hvilken
		hvilket dette denne disse nogen noget nogle anden andet andre ingen intet samt uden inden siden gennem hver
		hvert skulle kunne ville må måtte dem ham hende enhver således dog både været før samme selv hos herunder
		henhold får først hele uanset via per begge alt to tre ja nej min mit mine jer jeres haft have bør burde fik
		bliv mindre se`},
	{"nb no nn da", "Norwegian", `
		og det er en til på som med for den de av har et om ikke der var han seg fra vi men jeg ble kan hun skal eller
		ved etter du man vil være hvis ut også hadde så nå enn over alle mot under mellom mer mye når bare inn bli blir
		blitt meg oss deg din ditt dine sin sitt sine hans hennes deres vår vårt våre hvor hva hvem hvilke hvilken
		hvilket dette denne disse noen noe annen annet andre ingen samt uten innen siden gjennom hver hvert skulle kunne
		ville må måtte dem ham henne at både dersom vært opp slik blant ei før samme selv kun hos her hele får først
		mindre innenfor henhold via per begge alt intet to tre se ja nei min mitt mine dere hatt ha bør burde fikk
		enhver hen`},
	{"nn no nb da", "Norwegian", `
		og det er ein til på som med for den dei av har eit om ikkje der var han seg frå vi men eg vart kan ho skal
		eller ved etter du vil vere viss ut også hadde så no enn over alle mot under mellom meir mykje når berre inn bli
		blir verte vert blitt meg oss deg din ditt dine sin sitt sine hans hennar deira vår vårt våre kvar kva kven
		dette denne desse nokon noko nokre annan anna andre ingen samt utan innan sidan gjennom kvart skulle kunne ville
		må måtte dykk dykkar at ei både dersom vore opp slik korleis før same sjølv her heile får først mindre via per
		begge alt to tre ja nei min mitt mine di me henne hatt ha bør burde fekk dokker`},
	{"is", "Icelandic", `
		og að er sem til um við með af en ekki var fyrir það hann því frá þess þá hefur eða hún eru þar ég sér hafa
		verið þetta þeir þau þær þeim hans hennar þeirra vera ef svo kom upp eftir undir yfir milli skal skulu má getur
		geta allir allt allar einnig þegar hvort hver hvað hvernig nema bæði þessi þessu þessum þessar okkar ykkar yðar
		mun verður verða hafi sé séu samkvæmt vegna ásamt eins þú þið mig þig hana okkur ykkur mér þér honum henni minn
		mín mitt þinn þín þitt sinn sín sitt ert erum eruð voru hef hafði höfum hafið varð get getum munu munum vil vill
		viljum þarf þurfa já nei`},
	{"fi", "Finnish", `
		ja on ei että se oli hän joka mutta tai ovat kun niin kuin myös sen ole mukaan jos nyt sekä voi vain hänen jotka
		sitä ollut tämä kanssa ne siitä mikä mitä jo olla sitten vielä tämän tässä näin eli joiden jonka jossa josta
		jolla johon siihen niiden näiden näitä tätä nämä ennen jälkeen välillä aikana asti alle yli ilman mukaisesti
		mukainen voidaan voivat tulee täytyy pitää eivät olisi olivat ellei koska jolloin kuten kaikki muu muut muita
		muun itse hyvin enemmän noin sinun meidän teidän heidän sinä minä me te he et en emme ette vai olet olemme
		kuitenkin vuoksi osalta enintään lisäksi eikä oleva olevan olevat ajan aina muuta muiden erikseen saa mikäli
		joita voit eri siltä silloin samassa saman samalla myöskään yhden vaikka tästä taikka osin näistä muusta
		kokonaan yksi tällöin kanssaan avulla mennessä kautta joista joille sille tälle hänelle siinä minun hänet minut
		sinut meidät teidät heidät minulle sinulle meille teille heille olen olette voin voimme voitte saat saavat kyllä
		älä sinulla meillä teillä hänellä heillä minulla täytyi`},
	{"et", "Estonian", `
		ja on ei et see oli ta kui mis ka või oma aga siis seda mida nii selle ning kes nad veel välja ole nende pärast
		enne kõik peab võib tema olid juba üle kuid ainult mille olema olla sest vastavalt kuni ilma vahel sellest
		millest peale all alla juures teie meie minu sinu nemad neid need tuleb saab saavad võivad peavad iga muu muud
		muude kohta jooksul korral alusel käesoleva käesolev poolt suhtes eest osas lisaks samuti ma me te sa kas kus
		kuidas mina sina sind teda meid teid mulle sulle talle meile teile neile olen oled oleme olete olnud pole jah
		võin võid võime võite pean pead peame peate saan saad saame saate`},
	{"lv", "Latvian", `
		un ir ar no par uz ka tas kas pēc bet to tā vai kā gan jau viņš nav lai arī pie līdz būt tiek vēl bija tikai ja
		šo šī šis tie viņa kuru kurā kurš kura kuras starp pirms bez zem virs caur saskaņā ne nevar var kad kur ko tam
		tās šajā šīs šie šādu katru katra visas visi jums jūs jūsu mēs mūsu es savu sava tiks tika esat esam pats kopā
		atbilstoši attiecībā būs jābūt nepieciešams tu viņi viņas man tev viņam mums viņiem mani tevi mūs mans tavs esmu
		esi biju būšu nebija varu vari varam varat jā nē`},
	{"lt", "Lithuanian", `
		ir yra iš kad su tai ne kaip bei už bet ar pagal buvo dėl nuo jis tik po prie apie jau per arba kuris kuri kurie
		kurių kuriuos iki jei jeigu taip pat turi gali būti būtų nėra šis ši šio šios šie šių tas ta to tą jo jos jų jūs
		jūsų jums mes mūsų aš savo visi visų visus kiekvienas be tarp prieš virš arti tuo tam kai kur kas ką kurio
		kurios kurį taikomas taikoma bus būna vadovaujantis tu ji jie man tau jam jai jiems mane tave mus mano tavo esu
		esi esame esate buvau galiu galime galite turiu turime turite`},
	{"pl", "Polish", `
		na do się nie jest to że jak ale po co tak za od jego są dla ich przez być już tylko oraz ze czy który która
		które których którym którego której jako lub przy może mogą także pod nad przed między bez został została
		zostały było była był były jej ją go mu im nas nam was wam my ty ja ten ta te tego tej tych tym tymi tę też gdy
		jeśli jeżeli kiedy gdzie ma mają można należy każdy każda każde wszystkie wszystkich innych inne podczas według
		zgodnie we ku pan pani państwo państwa on ona ono wy oni one mnie ciebie ci mi mój moja moje twój twoja twoje
		nasz nasza nasze jestem jesteś jesteśmy jesteście byłem będę będziesz będziemy będą mam masz mamy macie mogę
		możesz możemy możecie swój swoje`},
	{"cs sk", "Czech", `
		se na je to že ve do by pro ale jako za si po ze aby tak jsou nebo bylo byl byla byly být které který která
		kteří kterého kterým kterých od při podle jeho jejich její jen již také bude budou může mohou jsem jsme jste
		není nejsou mezi před bez nad pod až když kdy kde kdo co jak tento tato toto tyto této tohoto těchto tím tom ten
		ta ty však ani pokud pouze nejen každý každá všechny všech vás vám váš vaše nás nám náš naše ke ku či než pak
		musí má mají dle jež jehož tedy proto protože jestliže lze nemůže vždy včetně případě ji žádný žádné žádným
		jejíž jím jimi ní něj něm nich nim nimi jeden jedna jedno další kromě já my vy on ona ono oni mě mne tě tebe mi
		ti ho jí jim můj moje tvůj tvoje jsi budu budeš budeme budete mám máš máme máte mohu můžu můžeš můžeme můžete
		chci chceš chce chceme chcete musím musíš musíme musíte ano ne své svůj svou svého byste bych bychom už možno`},
	{"sk cs", "Slovak", `
		sa na je to že vo do by pre ale ako za si po zo aby tak sú alebo bolo bol bola boli byť ktoré ktorý ktorá ktorí
		ktorého ktorým ktorých od pri podľa jeho ich jej len už tiež bude budú môže môžu som sme ste nie medzi pred bez
		nad pod až keď kedy kde kto čo tento táto toto tieto tejto tohto týchto tým tom ten tá ty však ani pokiaľ iba
		nielen každý každá všetky všetkých vás vám váš vaše nás nám náš naše ku či než potom musí má majú ktorej preto
		pretože prípade ak možno nemôže vždy vrátane ju žiadny žiadne ním nimi nej ňom nich nim jeden jedna jedno ďalší
		okrem ja my vy on ona ono oni ma mňa teba mi ti ho im môj moja moje tvoj budem budeš budeme budete mám máš máme
		máte môžem môžeš môžeme môžete chcem chce chcete musím musíme musíte áno svoj svoje svoju musíš tvoje`},
	{"hr sr bs sh cnr", "Croatian, Bosnian or Serbian", `
		je se na da za su od kao koji koja koje kojih kojim kojoj što ali ili iz ne po do sa nije bi već samo može mogu
		biti bio bila bilo bili prema između pri zbog nakon prije ako kada kad gdje kako tako također takođe još sve svi
		svih svaki svaka ovaj ova ovo ove ovog ovim tog tom taj ta to te ti mi vi vas vam vaš vaša nas nam naš naša njih
		njihov njegov njezin njen ga joj mu im će ćete ćemo smo ste sam nisu bez pod nad kroz tokom tijekom mora moraju
		ima imaju odnosno sukladno ja on ona ono oni one mene tebe njega nje meni tebi njemu njoj nama vama njima moj
		moja moje tvoj svoj svoje svoju si nisam nismo niste budem bude budemo budete budu ću ćeš možeš možemo možete
		imam imaš imamo imate hoće želite moram moramo morate jesu`},
	{"sl", "Slovenian", `
		in je se na da za so ki ne pa po od kot pri tudi bi ali do iz ni bil bila bilo bili biti več le še že ter kar
		lahko ko če kako kjer med pred brez nad pod skozi zaradi glede glej ta to ti te tega tem teh tej tistih vse vsi
		vseh vsak vsaka naj bo bodo bomo boste smo ste sem niso nima ima imajo mora morajo njegov njihov njen svoj svoje
		kateri katera katere katerih katerega vas vam vaš vaše nas nam naš naše njih jih ga jo mu oziroma skladno zato
		ker saj torej jaz ja on ona oni one mene tebe njega nje meni njim moj moja moje tvoj svojo si nisem nismo niste
		bom boš imam imamo imate moram moramo morate tako mi vi`},
	{"hu", "Hungarian", `
		az és hogy nem is egy ez meg de ha csak már vagy mint még el azt ezt amely amelyek amelyet amelyben aki akik ami
		volt lesz van vannak lehet kell után szerint által között alatt miatt mellett során illetve valamint minden más
		sem se ki be le fel át ezek azok ennek annak ebben abban erre arra ön önnek önök mi ti én te ők nincs lett
		legyen kellett kerül kerülnek történő vonatkozó részére esetén alapján pedig így úgy olyan ilyen saját egyes
		engem téged őt őket minket nekem neked neki nekünk nekik vagyok vagyunk voltam voltunk voltak lenne volna
		kellene fog fogja tud tudja igen önt önnel`},
	{"tr", "Turkish", `
		ve bir bu için ile da de olarak olan daha en çok gibi ne kadar sonra ya ancak veya her ki ise değil olduğu olup
		olmak var yok tarafından göre ilgili üzere kendi biz siz sizin bizim onun şu ben sen onlar diğer tüm bütün aynı
		önce ayrıca hem eğer nasıl nedeniyle üzerinde içinde arasında altında karşı edilen eden edilir olur olabilir
		yapılan durumunda halinde itibaren kapsamında beni seni onu bizi sizi onları bana sana ona bize onlara benim
		senin onların idi değildir evet hayır olacak olacaktır olmalıdır olması vardır yoktur edebilir`},
	{"sq", "Albanian", `
		të në dhe për me që një nga është së më ka nuk si por kjo ky këtë do janë ose edhe tij saj tyre kanë ishte kur
		ku çdo pas para deri mbi nën ndërmjet pa sipas gjatë duke jetë qenë mund duhet kështu këto këta atë ato ata ne
		ju juaj jonë tonë vetëm shumë asnjë gjitha gjithë cili cila cilat cilët unë ti ai ajo mua ty na jam je jemi jeni
		isha ishin kam ke kemi keni kishte po jo im ime`},
	{"ga", "Irish", `
		an na agus ar is le do go sé tá sin bhí ag de seo nach ní mar ach iad bheith as leis faoi nó féin níos nuair gur
		idir chun aon gach sna sa san tar raibh atá beidh dá mbeidh againn agat agaibh orthu uile mé tú sí sibh siad mo
		ár bhur táim níl liom leat linn libh leo dom duit dúinn daoibh agam acu`},
	{"mt", "Maltese", `
		il ta li ma minn fil tal għal mill dan din dawn biex jew kien hija huwa mhux jista għandu għandha għandhom kull
		bejn wara qabel skont meta jekk iżda ukoll aktar kif jien hu aħna intom huma tiegħi tiegħek tiegħu tagħha tagħna
		tagħkom tagħhom kont kienet kienu għandi għandek għandna għandkom tista tistgħu iva`},
	{"eu", "Basque", `
		eta da bat ez du ere dira hau egin baina dute izan den zen edo dela beste oso bere hori duen diren behar ditu
		dituzte daiteke arte gabe bidez arabera ondoren zein baino baita dago daude gure zure horren honen horiek hauek
		ni zu bera gu zuek haiek nire haren haien naiz zara gara zarete dut duzu dugu duzue ditut bai`},
	{"cy", "Welsh", `
		yr yn ar ei mae am gan gyda neu fel wedi nid ac os bydd sydd hyn hwn hon eich eu ein bod oedd fod roedd rhaid
		gall ond hefyd wrth trwy drwy unrhyw pob dros rhwng cael byddwch chi ni fi ti nhw fy dy rwyf wyt rydym rydych
		maent oeddwn byddaf byddwn byddant yw ydw ydyn ydych oes gallwch gallaf gallwn arnoch na`},
	{"se", "Northern Sami", `
		ja lea leat ahte ii dat go mii dahje maid lei leai ledje leža sii son don mun dán dan dain daid gos nu eai gitta
		ovdal maŋŋil mat gii su muhto sáhttá galgá galget sáhttet buot eará das dás dasa dá mu min din sin iežas maŋŋá
		dihte mielde vuođul bokte haga gaskkas čađa lassin seammás moai doai soai dii mus dus munnje dutnje sutnje
		midjiide didjiide sidjiide lean leimme galgat galggat sáhtát sáhttit juo it in`},
	{"ru", "Russian", `
		не на что по как это его но они из который которые которая которых то за для от так же все она был была было
		были или быть при если только мы вы бы ее их об до после между без под над через также может могут должен должны
		этого этой этот эти этих том чем где когда уже еще ещё нет он ваш ваши вам вас нас нам наш согласно ты оно меня
		тебя её мне тебе ему ей им мой моя мое моё мои твой наша наше ваша ваше свой свою своей своих будет будут будем
		будете буду есть да можно нужно могу можете можем`},
	{"uk", "Ukrainian", `
		не на що до як це його та але вони із який які яка яких то за для від так про всі усі вона був була було були
		або бути при якщо тільки ми ви її їх після між без під над через також може можуть повинен повинні цього цієї
		цей ці цих тому чим де коли вже ще немає він ваш ваші вам вас нас нам наш згідно ти воно мене тебе мені тобі
		йому їй їм мій моя моє мої твій наша наше ваша ваше свій свою своїх буде будуть будемо будете ні можна потрібно
		можу можете можемо по все`},
	{"be", "Belarusian", `
		не на што да як гэта яго але яны які якія якая якіх то за для ад так пра усе яна быў была было былі або быць пры
		калі толькі мы вы яе іх пасля паміж без пад над праз таксама можа могуць павінен павінны гэтага гэтай гэты гэтыя
		дзе ўжо яшчэ няма ёсць ён ваш вам вас нас нам наш згодна ты яно мяне цябе мне табе яму ёй ім мой мая маё мае
		твой свой сваю будзе будуць можна трэба магу можаце можам`},
	{"bg", "Bulgarian", `
		на за да от се не по са че като при до или то който която което които но си със ще бъде има това тази този тези
		след между преди без под над през също може могат трябва бил била било били всички всеки те той тя ние вие ви ни
		му им ако когато където как какво само още вече няма съгласно във ги го аз мен теб него нея нас вас тях ме ми
		мой моя мое мои твой наш наша ваш вашата вашето съм сме сте беше бяха бъдат имат имате мога можете можем искате`},
	{"mk", "Macedonian", `
		на во за да од се со не по дека како при до или то кој која кое кои но си ќе биде има ова оваа овој овие меѓу
		пред без под над преку исто така може можат треба бил била било биле сите секој тие тој таа ние вие ви ни му им
		ако кога каде што само уште веќе нема според ги го ја сум сме сте јас мене тебе него неа нас вас нив ми те мој
		моја мое твој наш ваш свој беше беа бидат имаат имате можам можете можеме`},
	{"sr bs sh cnr", "Serbian", `
		је се на да за су од као који која које којих којим што али или из не по до са није би већ само може могу бити
		био била било били према између при због након пре ако када где како тако такође још све сви свих сваки овај ова
		ово ове овог овим тог том тај та то те ти ми ви вас вам ваш нас нам наш њих његов њен га му им ће смо сте сам
		нису ја он она оно они мене тебе њега мени њему нама вама њима мој моја моје твој свој своје си нисам буде
		будете буду ћу ћеш ћемо ћете можемо можете имам има имамо имате имају морате мора јесте`},
	{"el", "Greek", `
		και το του της να με για την τον τα των από που σε στο στη στην στον οι θα είναι δεν ένα μια μία αν ως ότι αυτό
		αυτή αυτός αλλά κατά μετά πριν όταν όπως ήταν έχει έχουν μπορεί πρέπει σας μας τους τις στα στις στους κάθε όλα
		όλες εγώ εσύ εμείς εσείς μου σου εμάς εσάς είμαι είσαι είμαστε είστε έχω έχεις έχουμε έχετε είχε μπορώ μπορείτε
		μπορούμε μπορούν ναι όχι`},
}

// inNames has short words that also stand in names of people, places and works in a text in another
// language. They count as words of their languages, but are no evidence without other words.
const inNames = `of the and in im am der die das den dem des zu zur zum vom von van ter ten til per du de la le les las los
	el del della delle di da do dos en et al san sur`

// scripts has the languages that are not written with Latin letters, as far as uacheck knows them.
var scripts = map[string][]*unicode.RangeTable{
	"ru": {unicode.Cyrillic}, "uk": {unicode.Cyrillic}, "be": {unicode.Cyrillic}, "bg": {unicode.Cyrillic}, "mk": {unicode.Cyrillic},
	"sr": {unicode.Cyrillic, unicode.Latin}, "bs": {unicode.Cyrillic, unicode.Latin}, "sh": {unicode.Cyrillic, unicode.Latin}, "cnr": {unicode.Cyrillic, unicode.Latin},
	"el": {unicode.Greek},
	"ar": {unicode.Arabic}, "fa": {unicode.Arabic}, "ur": {unicode.Arabic}, "he": {unicode.Hebrew}, "hi": {unicode.Devanagari}, "th": {unicode.Thai},
	"zh": {unicode.Han}, "ja": {unicode.Hiragana, unicode.Katakana, unicode.Han}, "ko": {unicode.Hangul, unicode.Han},
}

type script struct {
	letters *unicode.RangeTable
	name    string // of the language that a text in it seems to be in
	spaced  bool   // there are spaces between words
	stops   bool   // names look like sentences, but for the full stop
}

// alphabets are the scripts that uacheck counts, Latin first.
var alphabets = [...]script{
	{unicode.Latin, "", true, false}, // too many languages, and names in any text
	{unicode.Cyrillic, "a language with Cyrillic letters", true, false},
	{unicode.Greek, "Greek", true, false},
	{unicode.Arabic, "a language with Arabic letters", true, false},
	{unicode.Hebrew, "a language with Hebrew letters", true, false},
	{unicode.Devanagari, "a language with Devanagari letters", true, false},
	{unicode.Hangul, "Korean", true, false},
	{unicode.Thai, "Thai", false, false},
	{unicode.Hiragana, "Japanese", false, true},
	{unicode.Katakana, "Japanese", false, true},
	{unicode.Han, "a language with Chinese characters", false, true},
}

// names has those of tags that do not come first in a list, or have a longer name there.
var names = map[string]string{
	"no": "Norwegian", "bs": "Bosnian", "sh": "Serbo-Croatian", "cnr": "Montenegrin", "hr": "Croatian", "nn": "Norwegian Nynorsk",
	"ar": "Arabic", "fa": "Persian", "ur": "Urdu", "he": "Hebrew", "hi": "Hindi", "th": "Thai", "zh": "Chinese", "ja": "Japanese", "ko": "Korean",
}

// threeLetters has the tags of three letters for languages that have one of two.
var threeLetters = strings.Fields(`eng en deu de ger de nld nl dut nl afr af fra fr fre fr spa es por pt glg gl cat ca ita it
	ron ro rum ro swe sv dan da nor no nob nb nno nn isl is ice is fin fi est et lav lv lit lt pol pl ces cs cze cs slk sk slo sk
	hrv hr srp sr bos bs slv sl hun hu tur tr sqi sq alb sq gle ga mlt mt eus eu baq eu cym cy wel cy sme se rus ru ukr uk bel be
	bul bg mkd mk mac mk ell el gre el ara ar fas fa per fa urd ur heb he hin hi tha th zho zh chi zh jpn ja kor ko`)

// shortTag returns the tag of two letters for a language.
func shortTag(tag string) string {
	if len(tag) == 3 {
		if i := slices.Index(threeLetters, tag); i >= 0 {
			return threeLetters[i+1]
		}
	}
	return tag
}
