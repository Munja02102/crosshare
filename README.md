<p align="center"><img src="docs/slike/naslov.svg" alt="CrosShare: dva računara, dva miša, jedan sto" width="100%"></p>

<p align="center">
  <a href="https://github.com/Munja02102/crosshare/releases/latest"><b>Preuzmi najnoviju verziju</b></a> &nbsp;•&nbsp;
  <a href="https://github.com/Munja02102/crosshare/releases">Sve verzije</a> &nbsp;•&nbsp;
  <a href="#pokretanje">Pokretanje</a> &nbsp;•&nbsp;
  <a href="#korišćenje">Korišćenje</a>
</p>

CrosShare spaja dva Windows računara koji stoje jedan pored drugog. Gurni miš preko ivice ekrana i nastavi na drugom monitoru, **dok drugi korisnik radi na istom računaru**.

| | |
|---|---|
| **Dva korisnika istovremeno** | Svako ima svoj miš i svoj prozor u kom kuca. |
| **Zajednički clipboard** | Tekst, slike i fajlove kopiraš ovde, a pastuješ tamo. |
| **Fajlovi preko ivice** | Uhvati fajl, gurni ga na drugi monitor i pusti. |
| **Prozori preko ivice** | Uhvati prozor za naslov i radi u njemu na drugom računaru. |
| **Otvori kod drugog** | Ctrl+Alt+S otvori tvoju stranicu, fajl ili folder na drugom ekranu. |
| **Istorija kopiranog** | Ctrl+Alt+C pokaže poslednje kopirano sa oba računara, bez lozinki. |
| **„Vidi ovo“** | Drži Ctrl+Alt+A i drugi vidi gde pokazuješ. |
| **Šifrovana veza** | Direktno preko lokalne mreže, samo za onoga ko ima isti ključ. |
| **Jedan `.exe`** | Bez instalacije. Nove verzije stižu same. |

![Podešavanja, tema Prelaz: miš gura ivicu između dva monitora](docs/slike/prelaz.png)

| Kopirano sa oba računara | Sve verzije na jednom mestu |
|---|---|
| ![Spisak kopiranog, u tamnoj temi](docs/slike/kopirano.png) | ![Prozor Verzije](docs/slike/verzije.png) |

## Pokretanje

1. [Preuzmi `crosshare.exe`](https://github.com/Munja02102/crosshare/releases/latest) i stavi ga na oba računara. Na prvom ga pokreni duplim klikom da napravi `config.json`, pa ga zaustavi.
2. Kopiraj taj `config.json` na drugi računar. `key` mora biti isti na oba.
3. Pokreni program na oba, običnim duplim klikom. Administrator nije potreban. Računari se sami nađu u mreži i povežu.
4. Klikni na ikonu pored sata, pa na **Podešavanja**. Ako dva monitora u prozoru nisu raspoređena kao vaši, pritisni **Zameni strane**.

Ikona je siva dok čeka, a u boji kad se računari povežu.

Oba računara i čekaju vezu i zovu drugi, na istom portu. Dovoljno je da veza prođe u jednom smeru. Zato program radi i ako na jednom računaru Windows pita za dozvolu za mrežu, a ti ne možeš da je daš, ili ako mu je tamo port zauzet.

<details>
<summary><b>Kad ipak treba administrator</b></summary>

Windows ne dozvoljava običnom programu da klikće i kuca u prozorima koji rade kao administrator (Task Manager, neki instalacioni programi). Dok je takav prozor napred, drugi korisnik u njemu ne može da radi, a miš ne prelazi preko ivice. Program to jednom javi porukom. Ako ti to treba, pokreni CrosShare kao administrator, kao u starijim verzijama.

</details>

<details>
<summary><b>Uz GlobalProtect ili drugi VPN</b></summary>

CrosShare se pali i radi pored VPN-a, jer koristi samo lokalnu mrežu. Neki VPN-ovi preuzmu i lokalnu mrežu, i tada računari ne mogu da se povežu dok je on uključen. Kad program to prepozna, napiše u konzoli. CrosShare to ne zaobilazi: pristup lokalnoj mreži, ili sam program ako ga računar blokira, može da dozvoli samo onaj ko održava taj računar i VPN.

</details>

<details>
<summary><b>Ako se računari ne povežu</b></summary>

Neke mreže (na primer školske ili za goste) ne dozvoljavaju računarima da se sami nađu. Tada na bar jednom računaru otvori **Podešavanja**, izaberi temu **Veza**, upiši IP adresu drugog i pritisni **Poveži ponovo**. Ako ruter posle promeni tu adresu, a računari mogu da se nađu, program sam zapamti novu.

Dok program radi na oba računara, proveri sa svakog (upiši IP drugog):

```powershell
Test-NetConnection IP_DRUGOG_RACUNARA -Port 23000
```

`TcpTestSucceeded : True` bar sa jednog računara znači da je mreža u redu. Ako je na oba `False`, dozvoli port u PowerShell-u kao administrator:

```powershell
New-NetFirewallRule -DisplayName "CrosShare port" -Direction Inbound -Action Allow -Protocol TCP -LocalPort 23000 -RemoteAddress LocalSubnet
```

</details>

<details>
<summary><b>Prelazak sa CrossShare na CrosShare</b></summary>

Program se ranije zvao CrossShare (`crossshare.exe`). Postojeći `config.json` važi i dalje, a stara i nova verzija mogu međusobno da se povežu. Windows dozvolu za mrežu pamti po imenu fajla, pa će za `crosshare.exe` možda ponovo pitati.

</details>

## Korišćenje

- Program radi u pozadini, sa ikonom pored sata (možda je pod strelicom `^`). Klik na nju otvara panel: gore su oba monitora uživo, a ispod su **Verzije**, **Podešavanja**, **Pauza**, **Kopirano**, **Konzola** i **Zaustavi**. Desni klik daje običan meni, bez spiska kopiranog.
- **Pauza** zaustavlja prelazak miševa u oba smera i vraća svakoga na svoj računar. Kopiranje i dalje radi. Traje dok je ne isključiš ili dok se program ne ugasi.
- U konzoli **Ctrl+C** zaustavlja program. Zatvaranje konzole na X ga ne zaustavlja.
- Gurni miš preko ivice da pređeš, i nazad da se vratiš. Računa se samo pomeraj kad je miš već na ivici (`edge_push_px`).
- **Ctrl+Alt+Home** vraća svakoga na svoj računar.
- **Ctrl+Alt+S** otvara kod drugog ono što je ispred tebe: stranicu iz pregledača, ili fajlove i foldere izabrane u Exploreru ili na desktopu. Fajlovi stižu u folder `CrosShare` u preuzimanjima i tamo ostaju. Jedan fajl ili folder se odmah otvori, a više njih se samo pokaže u folderu. Programi i skripte se nikad ne pokreću sami. Adresa se čita iz Chrome-a, Edge-a, Brave-a, Opere, Vivaldija i Firefoxa.
- **Ctrl+Alt+W** šalje prozor u kom radiš na sredinu drugog ekrana, bez prevlačenja. Ista prečica ga vraća, i kad si u njegovoj slici.
- **Ctrl+Alt+C** otvara pored miša spisak poslednjih 20 kopiranih tekstova i slika, sa oba računara. Broj, klik ili Enter pastuje, strelice biraju, **Delete** briše sa spiska, a **Esc** zatvara. Spisak je samo u memoriji i nestaje kad se program ugasi. Lozinke se preskaču: one koje menadžer lozinki označi, i sve što liči na lozinku. Fajlovi nisu na spisku.
- Prečice rade i kad si na drugom računaru, i tada važe za prozor u kom tamo radiš. Oba računara moraju da imaju verziju 3.0.
- Dok držiš **Ctrl+Alt+A**, oko tvog miša idu krugovi u tvojoj boji, na onom ekranu na kom je miš. Za krugove na drugom računaru i on mora da ima verziju 1.8.
- Kopirani tekst, slike i fajlovi rade u oba smera sa Ctrl+C / Ctrl+V. Clipboard je zajednički: važi ono što je poslednje kopirano, bilo ko da je kopirao.
- Fajlove možeš i da prevučeš: uhvati ih u Exploreru, gurni miš preko ivice dok držiš dugme i pusti ih na drugom računaru. Original ostaje na svom mestu. **Esc** ili povratak preko ivice prekida prevlačenje.
- Prozor uhvati za naslov i gurni preko ivice dok držiš dugme. Program i dalje radi na svom računaru, a drugi pokazuje njegovu živu sliku. U njoj klikćeš, kucaš, otvaraš menije i menjaš joj veličinu kao običnom prozoru. Traka na vrhu je u boji onoga čiji je prozor. Vrati ga dugmetom **Vrati** na njemu, sa spiska u Podešavanjima (tema **Sada**), ili ga gurni nazad preko ivice.
- Kopirani fajlovi preko 100 MB: prvi Ctrl+V pokreće preuzimanje, a posle zvučnog signala Ctrl+V ih pastuje.

## Nova verzija

Klikni na ikonu pored sata, pa na **Verzije**. Svaka verzija ima svoj poster sa spiskom novina, a listaš ih tako što povučeš poster, strelicama, točkićem ili klikom na mali poster ispod. Kad postoji novija, program to javi porukom i obojenim dugmetom u panelu, a ti klikneš **Ažuriraj**. Program proveri da li nova verzija radi, zameni se i sam se ponovo pokrene. Ništa ne moraš da kopiraš.

Nova verzija stiže na tri načina, a program uzme najbližu:

- **sa GitHub-a,** sa strane [Releases](https://github.com/Munja02102/crosshare/releases). Program sam pogleda posle pokretanja i zatim na svakih pola sata. Drugi računar ne mora da radi. Dugme **Proveri ima li nove** gleda odmah.
- **sa drugog računara**, preko vaše veze
- **iz foldera `nova`** pored programa, gde se ostavlja gotova verzija.

Verzija sa GitHub-a je potpisana vašim ključem (`key`). Program odbija svaku koja nije, pa niko drugi ne može da ti podmetne program. Ako promeniš ključ, verzija mora ponovo da se objavi. Program sa GitHub-a samo preuzima i ne šalje ništa o tebi ni o računaru. Gledanje se isključuje u Podešavanjima, u temi **Program**.

Ako u temi **Program** uključiš **Ažuriraj sam kad niko ne koristi računar**, program se ažurira sam, tek kad minut niko ne koristi miš i tastaturu i nijedan fajl se ne prenosi. Dugme **Vrati** te vraća na verziju pre poslednjeg ažuriranja i isključuje automatsko preuzimanje.

Stara verzija minut čuva novu. Ako nova za to vreme padne, stara se sama vrati, a u Verzijama piše šta se desilo. To važi za ažuriranja sa verzije 3.0 na novije.

Na strani [Releases](https://github.com/Munja02102/crosshare/releases) su sve verzije, pa možeš da izabereš i preuzmeš bilo koju. Program sam gleda GitHub od verzije 2.1. Starije do nje dođu preko drugog računara, iz foldera `nova` ili ručno.

## Podešavanja

Klikni na ikonu pored sata, pa na **Podešavanja**. Prozor koristi Edge, koji dolazi uz Windows, i dostupan je samo sa ovog računara dok je otvoren.

Gore su dva monitora u bojama vaših miševa. Dok ste povezani, između njih je most, a za vreme pauze ga nema. Na vrhu biraš temu, a monitori odmah odigraju ono što podešavaš. Prozor je svetao ili taman, kako je podešeno u Windowsu.

- **Sada:** ko je gde, kašnjenje veze, prozori koji su na drugom ekranu, **Pauza** i **Zameni strane**. Fajl koji putuje vidi se na dnu monitora na svakoj temi.
- **Ti:** tvoje ime, boja i veličina miša. Gore je tvoj miš onakav kakav ga vidi drugi. Znak **+** otvara sve ostale boje.
- **Gost:** boja gosta i da li mu se vidi ime.
- **Prelaz:** koliko jako treba gurnuti ivicu, da li prelaze prozori, da li te igra zadržava i koliki se fajlovi šalju odmah.
- **Kopirano:** spisak kopiranog, brisanje i da li se uopšte pamti.
- **Prečice:** sve prečice. Pređi mišem preko jedne i monitori je pokažu.
- **Veza:** adresa, port, ključ i da li se računari sami nalaze.
- **Program:** pokretanje sa računarom i ažuriranje.

**CrosShare se pali sa računarom** pokreće program čim se prijaviš u Windows, bez pitanja i bez administratora. Ako ga uključiš dok CrosShare radi kao administrator, tako će se i paliti, a isključuje se takođe kao administrator. Uključi ga na svakom računaru posebno. Važi za `crosshare.exe` iz kog je uključeno, pa ako premestiš folder, uključi ga ponovo.

Izmene se čuvaju same i važe odmah. Samo adresa, port i ključ čekaju dugme **Poveži ponovo**. Posle njih, i posle zamene strana, program se sam ponovo pokrene i otvori prozor.

Sve se čuva u `config.json` pored `crosshare.exe`. Ako u taj folder sme da piše samo administrator, čuva se u `%LOCALAPPDATA%\CrosShare`, a nove verzije ne mogu same da se instaliraju dok program ne premestiš. Možeš da ga menjaš i ručno, ali tada sam ponovo pokreni program.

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
| `share_windows` | Da li prozori mogu da pređu na drugi računar, prevlačenjem ili prečicom. Podrazumevano `true`, a mora da bude uključeno na oba. |
| `my_ghost_color` | Boja tvog kursora dok drugi korisnik koristi pravi. |
| `edge_push_px` | Koliko piksela treba gurnuti preko ivice da miš pređe. Podrazumevano 50, a 0 znači odmah. Svaki računar ima svoje podešavanje. |
| `auto_update` | Ako je `true`, program sam preuzima novu verziju kad niko ne koristi računar. Podrazumevano `false`. |
| `online_updates` | Da li program traži nove verzije na GitHub-u. Podrazumevano `true`. |
| `clip_history` | Da li se pamti poslednje kopirano. Podrazumevano `true`. |
| `prefetch_mb` | Do ove veličine se fajlovi šalju odmah, i kopirani i prevučeni. |

## Ograničenja

<details>
<summary><b>Šta još ne može ili radi drugačije</b></summary>

- Dok jedan korisnik drži dugme miša, klikovi i kucanje drugog čekaju da ga pusti. Klikovi koji čekaju duže od 1,5 s se odbacuju, kucanje ne.
- Lozinka koju menadžer lozinki nije označio prepoznaje se samo po izgledu. Jednostavna, na primer jedna obična reč, može da ostane na spisku. Tada je obriši dugmetom ×, ili isključi pamćenje.
- Ctrl+Alt+S šalje stranicu, fajl ili folder. Dokument otvoren u Wordu ili drugom programu ne može tako, nego izaberi njegov fajl u Exploreru, ili pošalji prozor sa Ctrl+Alt+W.
- Ažuriranje sa GitHub-a radi samo za računare sa istim ključem kojim je verzija potpisana. Ko ima svoj ključ, program preuzima ručno sa strane Releases.
- Prozori treba da budu jedan pored drugog. Ako se preklapaju ili su preko celog ekrana, smenjivaće se napred-nazad dok oba kucaju.
- Prevlačenje traži novu verziju na oba računara. Ako je na drugom stara, prevučeni fajlovi mu završe na clipboard-u.
- Prevučeni fajlovi veći od `prefetch_mb` čitaju se dok se kopiraju. Explorer to podržava, ali neki programi primaju samo manje fajlove. Za njih koristi Ctrl+C i Ctrl+V.
- Prevučen prozor ostaje i na ekranu svog računara, iza ostalih. Kad neko klikne u njegovu sliku, iskoči napred. Točkić radi i bez toga.
- Zvuk prevučenog prozora ostaje na njegovom računaru, a zaštićen video (Netflix) je crn. Windows 10 oko takvog prozora na njegovom ekranu crta žuti okvir. Igre često neće raditi.
- Dok gost radi na tvom računaru, tvoj prevučen prozor na njegovom može samo da se gleda.
- Prevlačenje prozora traži verziju 1.7 na oba računara. Slika ide preko grafičke karte. Ako karta to ne ume, radi procesor, pa je opterećenje veće.
- U program pokrenut kao administrator fajl ne može da se spusti, a drugi u njemu ne može da radi ako CrosShare nije pokrenut kao administrator.
- Otvoreni meniji mogu da se zatvore kad drugi korisnik klikne ili kuca.
- Oba korisnika u istom prozoru dele kursor za tekst.
- UAC ekran, Ctrl+Alt+Del i zaključan ekran ne rade preko mreže. Igre često neće raditi istovremeno.

</details>

## Kako radi

Windows ima samo jedan pravi kursor i jedan prozor u fokusu. CrosShare hvata miš i tastaturu oba korisnika i pozajmljuje fokus i kursor onome kome trebaju. Unos drugog za to vreme čeka u redu, obično samo trenutak.

Kod je u folderu [program](program). Napisan je u Go-u (verzija je u `program/go.mod`) i nema spoljnih zavisnosti. Gotovi programi su na strani Releases. `config.json` sa ključem nikad nije na GitHub-u. Izgradnja:

```powershell
go -C program build -trimpath -ldflags "-s -w -H windowsgui" -o crosshare.exe .
```

Sliku prozora hvata i komprimuje grafička karta (H.264), u zasebnom procesu i preko zasebne veze. Oni postoje samo dok je neki prozor prevučen, pa u mirovanju ne troše ništa.

Struktura koda, testovi i pravila za rad na projektu su u [CLAUDE.md](CLAUDE.md).