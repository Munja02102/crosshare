# CrosShare

CrosShare spaja dva Windows računara koji stoje jedan pored drugog, tako da dva korisnika mogu da rade zajedno. Svako može mišem da pređe preko ivice ekrana na drugi monitor i da tamo klikće, kuca i pastuje, **dok drugi korisnik radi na istom računaru**.

- **Dva korisnika istovremeno.** Svako ima svoj kursor i svoj prozor u kom kuca. Kursor gosta je u boji i pored njega piše ime.
- **Zajednički clipboard.** Tekst, slike i fajlovi se kopiraju na jednom računaru, a pastuju na drugom.
- **Prevlačenje fajlova.** Uhvati fajl, gurni ga mišem preko ivice i pusti ga na drugom računaru.
- **Prevlačenje prozora.** Uhvati prozor za naslov, gurni ga preko ivice i radi u njemu na drugom računaru.
- **„Vidi ovo“.** Drži Ctrl+Alt+A i oko tvog miša idu krugovi u tvojoj boji, da drugi vidi gde pokazuješ.
- **Podešavanja u prozoru.** Dva monitora uživo pokazuju ko je gde i šta svako podešavanje radi.
- **Nove verzije sa GitHub-a.** Svaki računar ih sam nađe, i kad drugi ne radi.
- **Šifrovana veza.** Računari se povezuju direktno preko lokalne mreže, a poveže se samo onaj ko ima isti ključ.
- **Jedan `.exe`, bez instalacije.** Program nikad ne prenosi sliku celog ekrana, nego samo prozor koji sam prevučeš.

## Pokretanje

1. Kopiraj isti `crosshare.exe` na oba računara. Na prvom ga pokreni kao administrator da napravi `config.json`, pa ga zatvori.
2. Kopiraj taj `config.json` na drugi računar. `key` mora biti isti na oba.
3. Pokreni program kao administrator na oba. Računari se sami nađu u mreži i povežu.
4. Klikni na ikonu pored sata, pa na **Podešavanja**. Ako polovine prozora nisu raspoređene kao vaši monitori, pritisni **Zameni strane**.

Ikona je siva dok čeka, a u boji kad se računari povežu.

Oba računara i čekaju vezu i zovu drugi, na istom portu. Dovoljno je da veza prođe u jednom smeru.

### Prelazak sa CrossShare na CrosShare

Program se ranije zvao CrossShare (`crossshare.exe`). Postojeći `config.json` važi i dalje, a stara i nova verzija mogu međusobno da se povežu. Windows dozvolu za mrežu pamti po imenu fajla, pa će za `crosshare.exe` možda ponovo pitati.

### Ako se ne poveže

Neke mreže (na primer školske ili za goste) ne dozvoljavaju računarima da se sami nađu. Tada na bar jednom računaru otvori **Podešavanja**, izaberi karticu **Veza**, upiši IP adresu drugog i pritisni **Poveži ponovo**. Ako ruter posle promeni tu adresu, a računari mogu da se nađu, program sam zapamti novu.

Dok program radi na oba računara, proveri sa svakog (upiši IP drugog):

```powershell
Test-NetConnection IP_DRUGOG_RACUNARA -Port 23000
```

`TcpTestSucceeded : True` bar sa jednog računara znači da je mreža u redu. Ako je na oba `False`, dozvoli port u PowerShell-u kao administrator:

```powershell
New-NetFirewallRule -DisplayName "CrosShare port" -Direction Inbound -Action Allow -Protocol TCP -LocalPort 23000 -RemoteAddress LocalSubnet
```

## Korišćenje

- Program radi u pozadini, sa ikonom pored sata (možda je pod strelicom `^`). Klik na nju otvara panel: gore je mapa oba monitora uživo, a ispod su **Verzije**, **Podešavanja**, **Pauza**, **Konzola** i **Zaustavi**. Desni klik daje isto kao običan meni.
- **Pauza** zaustavlja prelazak miševa u oba smera i vraća svakoga na svoj računar. Kopiranje i dalje radi. Traje dok je ne isključiš ili dok se program ne ugasi.
- U konzoli **Ctrl+C** zaustavlja program. Zatvaranje konzole na X ga ne zaustavlja.
- Gurni miš preko ivice da pređeš, i nazad da se vratiš. Računa se samo pomeraj kad je miš već na ivici (`edge_push_px`).
- **Ctrl+Alt+Home** vraća svakoga na svoj računar.
- Dok držiš **Ctrl+Alt+A**, oko tvog miša idu krugovi u tvojoj boji, na onom ekranu na kom je miš. Za krugove na drugom računaru i on mora da ima verziju 1.8.
- Kopirani tekst, slike i fajlovi rade u oba smera sa Ctrl+C / Ctrl+V. Clipboard je zajednički: važi ono što je poslednje kopirano, bilo ko da je kopirao.
- Fajlove možeš i da prevučeš: uhvati ih u Exploreru, gurni miš preko ivice dok držiš dugme i pusti ih na drugom računaru. Original ostaje na svom mestu. **Esc** ili povratak preko ivice prekida prevlačenje.
- Prozor uhvati za naslov i gurni preko ivice dok držiš dugme. Program i dalje radi na svom računaru, a drugi pokazuje njegovu živu sliku. U njoj klikćeš, kucaš, otvaraš menije i menjaš joj veličinu kao običnom prozoru. Traka na vrhu je u boji onoga čiji je prozor. Vrati ga dugmetom **Vrati** na njemu, sa spiska u Podešavanjima (kartica **Sada**), ili ga gurni nazad preko ivice.
- Kopirani fajlovi preko 100 MB: prvi Ctrl+V pokreće preuzimanje, a posle zvučnog signala Ctrl+V ih pastuje.

## Nova verzija

Klikni na ikonu pored sata, pa na **Verzije**. Svaka verzija ima svoj poster sa spiskom novina, a listaš ih tako što povučeš poster, strelicama, točkićem ili klikom na mali poster ispod. Kad postoji novija, program to javi porukom i obojenim dugmetom u panelu, a ti klikneš **Ažuriraj**. Program proveri da li nova verzija radi, zameni se i sam se ponovo pokrene. Ništa ne moraš da kopiraš.

Nova verzija stiže na tri načina, a program uzme najbližu:

- **sa GitHub-a.** Program sam pogleda posle pokretanja i zatim na svakih pola sata. Drugi računar ne mora da radi. Dugme **Proveri ima li nove** gleda odmah.
- **sa drugog računara**, preko vaše veze
- **iz foldera `nova`** pored programa, gde se ostavlja gotova verzija.

Verzija sa GitHub-a je potpisana vašim ključem (`key`). Program odbija svaku koja nije, pa niko drugi ne može da ti podmetne program. Ako promeniš ključ, verzija mora ponovo da se objavi. Program sa GitHub-a samo preuzima i ne šalje ništa o tebi ni o računaru. Gledanje se isključuje u Podešavanjima, na kartici **Program**.
Ako na kartici **Program** uključiš **Ažuriraj sam kad niko ne koristi računar**, program se ažurira sam, tek kad minut niko ne koristi miš i tastaturu i nijedan fajl se ne prenosi. **Vrati prethodnu** te vraća na onu pre poslednjeg ažuriranja i isključuje automatsko preuzimanje.

Sa GitHub-a preuzimaju računari koji već imaju verziju 2.0. Računar sa verzijom od 1.5 do 1.9 do nje dođe preko drugog računara ili iz foldera `nova`.

## Podešavanja

Klikni na ikonu pored sata, pa na **Podešavanja**. Prozor koristi Edge, koji dolazi uz Windows, i dostupan je samo sa ovog računara dok je otvoren.

Gornji deo prozora je scena: dva monitora u bojama vaših miševa. Dole biraš karticu, a scena odmah odigra ono što podešavaš.

- **Sada:** ko je gde, kašnjenje veze, spisak prozora koji su prešli preko ivice, **Pauza** i **Zameni strane**. Fajl koji putuje vidi se na dnu scene na svakoj kartici.
- **Ti:** tvoje ime, boja i veličina miša. Na sceni je tvoj miš onakav kakav ga vidi drugi. Znak **+** otvara sve ostale boje.
- **Gost:** boja gosta i da li mu se vidi ime.
- **Prelaz:** koliko jako treba gurnuti ivicu, da li prelaze prozori, da li te igra zadržava i koliki se fajlovi šalju odmah.
- **Veza:** adresa, port, ključ i da li se računari sami nalaze.
- **Program:** pokretanje sa računarom, ažuriranje i dve prečice, prikazane na sceni.
- **CrosShare se pali sa računarom** pokreće program kao administrator čim se prijaviš u Windows, bez pitanja. Uključi ga na svakom računaru posebno. Važi za `crosshare.exe` iz kog je uključeno, pa ako premestiš folder, uključi ga ponovo.
- Izmene se čuvaju same i važe odmah. Samo adresa, port i ključ čekaju dugme **Poveži ponovo**. Posle njih, i posle zamene strana, program se sam ponovo pokrene i otvori prozor.

Sve se čuva u `config.json` pored `crosshare.exe`. Možeš da ga menjaš i ručno, ali tada sam ponovo pokreni program.

| Polje | Značenje |
|---|---|
| `peer` | IP drugog računara. Može da ostane prazno ako je `discover` uključen. |
| `discover` | Da li program sam traži drugi računar u mreži. Podrazumevano `true`. |
| `port` | Isti na oba, podrazumevano 23000. |
| `peer_side` | Gde je drugi monitor: na jednom računaru `"right"`, na drugom `"left"`. |
| `key` | Tajni ključ, isti na oba. Ko ga ima može da upravlja računarom, pa ga ne deli. |
| `cursor_color` | Boja kursora drugog korisnika na ovom ekranu. |
| `cursor_size` | Veličina tvog miša na **drugom** računaru, od 20 do 160 piksela. Podrazumevano 40. Oba računara moraju da imaju verziju sa ovom opcijom. |
| `name` | Tvoje ime, najviše 24 znaka. Drugi korisnik ga vidi pored tvog miša. Prazno znači ime računara. |
| `show_names` | Da li se na ovom ekranu vidi ime gosta pored njegovog miša. |
| `stay_in_games` | Ako je `true`, miš ne prelazi dok je igra ili video preko celog ekrana. |
| `share_windows` | Da li prozori mogu da se prevuku na drugi računar. Podrazumevano `true`, a mora da bude uključeno na oba. |
| `my_ghost_color` | Boja tvog kursora dok drugi korisnik koristi pravi. |
| `edge_push_px` | Koliko piksela treba gurnuti preko ivice da miš pređe. Podrazumevano 50, a 0 znači odmah. Svaki računar ima svoje podešavanje. |
| `auto_update` | Ako je `true`, program sam preuzima novu verziju kad niko ne koristi računar. Podrazumevano `false`. |
| `online_updates` | Da li program traži nove verzije na GitHub-u. Podrazumevano `true`. |
| `prefetch_mb` | Do ove veličine se fajlovi šalju odmah, i kopirani i prevučeni. |

## Ograničenja

- Dok jedan korisnik drži dugme miša, klikovi i kucanje drugog čekaju da ga pusti. Klikovi koji čekaju duže od 1,5 s se odbacuju, kucanje ne.
- Prozori treba da budu jedan pored drugog. Ako se preklapaju ili su preko celog ekrana, smenjivaće se napred-nazad dok oba kucaju.
- Prevlačenje traži novu verziju na oba računara. Ako je na drugom stara, prevučeni fajlovi mu završe na clipboard-u.
- Prevučeni fajlovi veći od `prefetch_mb` čitaju se dok se kopiraju. Explorer to podržava, ali neki programi primaju samo manje fajlove. Za njih koristi Ctrl+C i Ctrl+V.
- Prevučen prozor ostaje i na ekranu svog računara, iza ostalih. Kad neko klikne u njegovu sliku, iskoči napred. Točkić radi i bez toga.
- Zvuk prevučenog prozora ostaje na njegovom računaru, a zaštićen video (Netflix) je crn. Windows 10 oko takvog prozora na njegovom ekranu crta žuti okvir. Igre često neće raditi.
- Dok gost radi na tvom računaru, tvoj prevučen prozor na njegovom može samo da se gleda.
- Prevlačenje prozora traži verziju 1.7 na oba računara. Slika ide preko grafičke karte. Ako karta to ne ume, radi procesor, pa je opterećenje veće.
- U program pokrenut kao administrator fajl ne može da se spusti.
- Otvoreni meniji mogu da se zatvore kad drugi korisnik klikne ili kuca.
- Oba korisnika u istom prozoru dele kursor za tekst.
- UAC ekran, Ctrl+Alt+Del i zaključan ekran ne rade preko mreže. Igre često neće raditi istovremeno.

## Kako radi

Windows ima samo jedan pravi kursor i jedan prozor u fokusu. CrosShare hvata miš i tastaturu oba korisnika i pozajmljuje fokus i kursor onome kome trebaju. Unos drugog za to vreme čeka u redu, obično samo trenutak.

Program je napisan u Go-u (verzija je u `go.mod`) i nema spoljnih zavisnosti. Kod je u privatnom repozitorijumu, a gotov program se objavljuje u posebnom, javnom. `config.json` nije ni u jednom. Izgradnja:

```powershell
go build -trimpath -ldflags "-s -w -H windowsgui" -o crosshare.exe .
```

Sliku prozora hvata i komprimuje grafička karta (H.264), u zasebnom procesu i preko zasebne veze. Oni postoje samo dok je neki prozor prevučen, pa u mirovanju ne troše ništa.

Struktura koda, testovi i pravila za rad na projektu su u [CLAUDE.md](CLAUDE.md).
