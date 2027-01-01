# CrosShare: uputstvo za Claude

Program za Windows (Go, samo standardna biblioteka) sa kojim dva korisnika istovremeno rade na dva računara jedan pored drugog. Šta radi i kako se koristi piše u [README.md](README.md). Korisnik piše na srpskom, latinicom; odgovaraj isto tako.

**Novi razgovor?** Prvo pročitaj [docs/plan.md](docs/plan.md), deo „Gde smo stali“: šta je objavljeno, šta čeka korisnika i šta još nije probano. Kad završiš veći posao, osveži taj deo.

## Dve kopije projekta

Korisnik svakodnevno koristi program, pa se na njemu radi u odvojenoj kopiji:

| Folder | Grana | Čemu služi |
|---|---|---|
| koren projekta | `main` | Stabilna verzija. Odavde korisnik pokreće `crosshare.exe`, i ovde je njegov `config.json`. |
| `dev/` | `dev` | Git worktree. **Sve izmene i probna izgradnja idu ovde.** |

Pravila:

1. Menjaj fajlove samo u `dev/` i tamo komituj, u malim celinama. U korenu ne menjaj kod.
2. U `main` spajaj tek kad korisnik kaže da je nova verzija dobra: `git merge --ff-only dev` iz korena.
3. Svaka verzija za korisnika dobija novi broj i opis na vrhu `program/changelog.json`, u istom komitu u kom je završena. Piši kratko, šta korisnik dobija, bez tehničkih reči. Vrste su `novo`, `bolje` i `popravljeno`. Nacrtaj i poster `program/art/<broj>.svg` (vidi niže).
4. Kad u `main` spojiš novu verziju programa, pokreni iz korena `powershell -ExecutionPolicy Bypass -File tools\release.ps1`. Skripta ostavi gotovu verziju u folderu `nova`, a program je sam ponudi u prozoru Verzije. Šta je novije odlučuje vreme komita, a ne broj, pa izgradnja sa nesačuvanim izmenama nije verzija. Za izmene samo u dokumentaciji ovo nije potrebno.
   Sa `-GitHub` skripta verziju i objavi: pošalje oznaku `v<broj>` i potpisan program u skrivenoj grani `refs/izdanja/v<broj>`, a GitHub od toga napravi izdanje na strani Releases (`.github/izdanja.ps1`). Odatle ga svaki računar sam povuče. Objavi tek kad korisnik kaže da je verzija dobra. Isti broj ne može da se objavi dva puta.
5. `crosshare.exe` u korenu ne prepisuj. Zameni ga korisnik klikom na **Ažuriraj**, a drugi računar ga povuče sa GitHub-a ili preko veze. Ne gasi program sam, nego zamoli korisnika (desni klik na ikonu, pa **Zaustavi**). Koja verzija kod njega radi vidiš tako što uporediš `Get-FileHash` tog fajla sa programom sa strane Releases.
6. Ako `dev/` ne postoji, napravi ga iz korena: `git worktree add dev dev`.
7. `config.json` sadrži tajni ključ. Nikad ga ne komituj, ne kopiraj u odgovore i ne ispisuj `key`.
8. Sve je u **jednom** repozitorijumu, `Munja02102/crosshare` (remote `origin`), jer je korisnik tako tražio. Programi preuzimaju verzije bez prijave, pa rade samo dok je repozitorijum javan. Zato ništa lično ne sme u komite, ni na slike (imena su Ana i Milica, a ne ime računara ili prava IP adresa). Posle spajanja u `main` pošalji obe grane: `git push origin main dev`. Vidljivost ne menjaj bez izričitog zahteva. Autor komitova je GitHub ime sa skrivenom adresom (`users.noreply.github.com`), već podešeno u `git config` ovog projekta. Pravi mejl korisnika ne sme nigde u projekat.

Worktree koristi relativne putanje, pa preimenovanje foldera projekta ne kvari git.

Iz korena `dev` znači i folder i granu, pa neke git komande odbiju da rade. Tada napiši `refs/heads/dev`.

### GitHub

- `gh` nije instaliran. Prijavu pamti Git Credential Manager (`credential.helperselector.selected` je `manager`).
- Ako slanje javi „user interactivity has been disabled“, prijava je istekla, a komanda ne sme da otvori prozor. Pokreni isto slanje u Terminal panelu aplikacije i zamoli korisnika da se prijavi. Lozinku uvek unosi on.
- Pre slanja proveri da `config.json`, ključ i pravi mejl nisu u komitima.

### Kako izgleda jedna objava

1. U `dev/`: izmena, testovi, novi unos u `program/changelog.json`, poster, README i ovaj fajl. Komit.
2. Obični testovi u dve grupe (vidi niže). Ako je menjan unos, prozori ili `internal/win`, i testovi na desktopu, uz dozvolu korisnika.
3. Provera da u razlici prema `origin/main` nema ključa, mejla ni imena računara.
4. Iz korena: `git merge --ff-only refs/heads/dev`, pa `tools\release.ps1 -GitHub`. Skripta sama pošalje `main`, `dev` i oznaku.
5. Za minut ili dva proveri da `https://github.com/Munja02102/crosshare/releases/latest/download/izdanje.json` ima novu verziju i da se njen program preuzima.

GitHub posle slanja nekoliko sekundi, a nekad i minut, pokazuje staro stanje. Pre zaključka da nešto nije uspelo proveri ponovo.

## Struktura

Sav kod je u folderu `program/` (Go modul), da bi početna strana na GitHub-u bila pregledna. U korenu ostaju samo `README.md`, `CLAUDE.md`, `docs/`, `tools/` i `.github/`. Novi fajl sa kodom ide u `program/`.

Putanje su iz `program/`, a one koje počinju kosom crtom iz korena:

| Fajl | Sadržaj |
|---|---|
| `main.go` | Ulaz, argumenti `-config`, `-viewer`, `-drag`, `-mirror`, `-restarted`, `-settings`, `-news`, `-version`, `-describe`, `-sign`, `-guard` i `-took`, jedna instanca, gašenje i ponovno pokretanje posle izmene veze. |
| `node.go` | `config.json` i `node`, koji povezuje sve delove. Prijem poruka (`node.frame`) i fajlovi preko `prefetch_mb`. |
| `settings.go`, `settings.html` | Prozor Podešavanja: lokalni HTTP server (127.0.0.1, token) i stranica u Edge prozoru. Stranica ima dva monitora sa mostom (`acts`, po jedan čin za svaku temu) i karticu sa kontrolama. |
| `theme.css` | Boje, traka na vrhu i kontrole za obe stranice. `settings.go` ga ubaci umesto `/*THEME*/`. |
| `autostart.go` | Pokretanje sa Windowsom: ključ Run za običan program, a zadatak `CrosShare` u Task Scheduleru kad radi kao administrator. |
| `update.go` | Nove verzije sa GitHub-a, sa drugog računara ili iz foldera `nova`: ponuda, provera, zamena `.exe` fajla i povratak na prethodnu. |
| `guard.go` | Stari program minut čuva novi (`-guard`) i vrati se ako novi padne. |
| `online.go` | Čitanje i preuzimanje verzije sa GitHub-a, potpis i provera potpisa. |
| `versions.html` | Prozor Verzije (launcher). Služi ga isti server kao Podešavanja, na adresi `/verzije`. |
| `art/` | Animirani poster za svaku verziju. Ugrađen je u program i putuje sa opisom verzije na drugi računar. |
| `changelog.json` | Spisak verzija koji korisnik vidi, najnovija prva. Ugrađen je u program. |
| `discover.go` | Pronalaženje drugog računara u mreži (UDP poziv potpisan ključem). |
| `arbiter.go` | Srce programa: čiji je fokus, čiji je pravi kursor, redovi čekanja i prelazak preko ivice. |
| `drag.go` | Prevlačenje fajlova: pomoćni proces (`-drag`) sa pravima Explorera, razgovor sa njim i čitanje velikih fajlova u delovima. |
| `hotkeys.go` | Prečice Ctrl+Alt+S, W i C, i `captor`: spisak koji dobija tastere jedne osobe bez fokusa. |
| `send.go` | „Pošalji na drugi ekran“: šta je u prozoru, provera adrese, čuvanje i otvaranje fajlova. |
| `history.go` | Istorija kopiranog i prepoznavanje lozinki. |
| `mirror.go` | Prevučeni prozori: ko je gde, poruke između računara, paljenje i gašenje pomoćnog procesa i treće veze. |
| `mirror_helper.go` | Pomoćni proces (`-mirror`): snima prozore ovog računara i prikazuje one sa drugog, sa menijima, dijalozima i trakom. |
| `hook.go` | Low-level hook za miš i tastaturu, prosleđuje unos arbiteru. |
| `link.go` | Mreža: TLS 1.3, dve TCP veze (unos, pa clipboard i fajlovi), treća za sliku prozora samo dok treba, izbor sesije, format poruka. |
| `clipboard.go` | Praćenje i postavljanje clipboard-a. |
| `files.go` | Ponuda, slanje i prijem fajlova, provera putanja. |
| `overlay.go` | Kursori u boji, sa imenom ili brojem fajlova. |
| `circles.go` | „Vidi ovo“: krugovi oko miša dok se drži Ctrl+Alt+A. |
| `tray.go` | Ikona pored sata i meni na desni klik. |
| `panel.go` | Panel koji se otvara klikom na ikonu. Program ga crta sam, bez Edge-a, da bi se otvorio odmah. |
| `sheet.go` | Svetla i tamna tema za ono što program sam crta, kratke poruke i spisak kopiranog. |
| `canvas.go` | Crtanje oblika i teksta. |
| `console.go` | Konzola sa porukama. To je drugi proces istog programa (`-viewer`). |
| `internal/win/` | Win32 pozivi: `win.go` (unos, fokus, prozori, hook), `desktop.go` (clipboard, slojeviti prozori), `shell.go` (ikona, meni, konzola), `ole.go` (COM za prevlačenje), `capture.go` (hvatanje i poređenje slika na grafičkoj karti), `video.go` (H.264 i prikaz), `group.go` (koji prozori idu zajedno, meniji, pomeranje), `look.go` (adresa iz pregledača i izabrani fajlovi preko COM-a, otvaranje, tamna tema), `registry.go` (podešavanja Windowsa za jednog korisnika), `priority.go`. |
| `/.github/` | `izdanja.ps1` od oznaka i `changelog.json` pravi izdanja za sve verzije koje ih nemaju. Sa `-Proba` samo ispiše šta bi uradio. |
| `/docs/slike/` | Slike za README.md. |
| `/tools/release.ps1` | Pravi gotovu verziju od grane `main` u folder `nova`, a sa `-GitHub` je i objavi. |
| `/tools/slikaj.ps1` | Slika Podešavanja i Verzije u pravom pokretu, bez prozora na ekranu, i meri koliko troše. |
| `tools/probe/` | Zaseban alat koji meri koliko brzo fokus može da se prebacuje. |
| `/docs/plan.md` | Šta je korisnik odložio, ideje, šta još nije probano na dva računara i plan za prebacivanje programa. Pročitaj ga kad korisnik pita šta je sledeće. |
| `link_test.go` | Testovi mreže, fajlova, podešavanja i ivice. Ne diraju miš. |
| `settings_test.go` | Testovi podešavanja, veličine kursora i ponovnog pokretanja. Ne diraju miš. |
| `discover_test.go`, `update_test.go` | Testovi pronalaženja, ažuriranja i pauze. Ne diraju miš. |
| `online_test.go` | Ažuriranje sa GitHub-a, protiv lokalnog servera. Testovi nikad ne idu na internet. |
| `speed_test.go` | Merenje onoga što program najčešće radi: `go test -run XXX -bench .`. Ne dira miš. |
| `focus_test.go`, `guard_test.go` | Čiji je prozor posle klika, i povratak posle pada. Ne diraju miš. |
| `send_test.go` | Lozinke, adrese, prečice, slanje fajlova. Ne dira miš. |
| `sheet_test.go` | Poruke i spisak kopiranog. Pojave se na trenutak na ekranu, miš i fokus se ne diraju. Sa `CROSSHARE_PICTURE=<folder>` snimi slike. |
| `circles_test.go` | Prečica i krugovi. Krugovi se na trenutak pojave u uglu ekrana, miš se ne dira. |
| `panel_test.go` | Izgled i dugmad panela. Sa `CROSSHARE_PICTURE=<folder>` snimi slike. |
| `autostart_test.go` | Ključ Run pod drugim imenom, a kao administrator pravi zadatak, pokreće ga i briše. Pusti ga oba puta, jer se jedan uvek preskoči. |
| `drag_test.go`, `internal/win/ole_test.go` | Testovi prevlačenja bez miša; fajlovi se daju pravom Exploreru. |
| `mirror_test.go`, `internal/win/video_test.go` | Slika prozora od početka do kraja, sa merenjem kašnjenja. Njihovi prozori stoje iza ostalih i ne diraju miš. |
| `desktop_test.go`, `drag_desktop_test.go`, `mirror_desktop_test.go`, `shortcuts_desktop_test.go`, `bench_test.go` | Test na pravom desktopu i merenje kašnjenja. **Pomeraju miš i kucaju.** |

## Na šta paziti u kodu

- Hook nit mora da bude brza: ništa što čeka mrežu ili disk ne sme u `physical*` metode. Slanje ide kroz red (`wire.post`).
- `arbiter.run` je jedini koji sme da poziva `deliver`, `takeFocus`, `takeCursor` i ostale metode za isporuku. Komentar „The caller holds mu“ shvati doslovno.
- Ako se promeni format poruka u `link.go`, povećaj `protocolVersion`. Tada novi `.exe` mora na oba računara, pa to reci korisniku.
- Poruke `msgVersion`, `msgProgramAsk` i `msgProgram`, okvir poruke, prvih 35 bajtova `hello` i polja `program` **nikad ne menjaj** (nova polja smeju da se dodaju). Preko njih se ažuriraju i računari sa različitim `protocolVersion` (`session.odd`).
- Nova vrsta poruke koju stara verzija sme da preskoči (kao `msgLook`) ne traži novi `protocolVersion`, jer `node.frame` preskače nepoznate.
- Novo polje u `config` traži: podrazumevanu vrednost u `defaultConfig`, proveru u `check`, polje u `settings.html`, red u README.md i odluku da li se primenjuje odmah (`node.apply`) ili traži ponovno pokretanje (`settings.save`).
- Prevlačenje radi pomoćni proces, jer Windows ne pušta fajlove iz Explorera u administratorski program. Glavni proces samo pritiska i pušta dugme. Pre puštanja dugmeta `settle` čeka da prozor ispod miša prihvati fajlove, a `jiggle` pomera miš za piksel, jer Windows bez pomeranja ne nastavlja prevlačenje.
- Pre otpuštanja dugmeta gosta koji nosi fajlove mora da se pozove `unhand`, inače fajlovi padnu gde se miš zatekne (`arbiter.release` to radi sam).
- Sve što troši za sliku prozora (grafička karta, koder, `PreciseTimer`) živi u pomoćnom procesu `-mirror`. `mirrors.rest` gasi njega i treću vezu kad nema prozora. Glavni proces ne sme da dobije ništa što radi stalno.
- `PreciseTimer` je obavezan dok se kodira: bez njega Intelov koder javlja gotovu sliku do 15 ms kasnije.
- Windows ume da šalje slike 60 puta u sekundi i kad se prozor ne menja, pa ih `Capture.Same` poredi na grafičkoj karti. Na putu su najviše dve slike (`inFlight`), da se ne gomilaju.
- Prozor van ekrana se zamrzne i ne može da se klikne, pa ga `FitOnScreen` uvek drži celog na ekranu. Sme da bude pokriven.
- Klik u sliku ide kroz `arbiter.reach`, koji prvo proveri da je pod mišem baš taj prozor. Klik na naslov ne pomera pravi prozor, nego sliku (`arbiter.frame`).
- Meniji i dijalozi se snimaju sa ekrana (`Grab`), jer `Windows.Graphics.Capture` odbija prozore koji ne primaju fokus. Kad ih prekriva tuđ prozor (`Popup.Covered`), ne snimaju se.
- Adrese Go promenljivih za COM u `capture.go` i `video.go` idu kroz `ptr`, koji ih drži na mestu.
- COM objekte u `ole.go` drži mapa `alive`. Sve iz tog fajla radi na jednoj niti koja je pozvala `OleInit`. Ako se ta nit gasi pre procesa, prvo mora `OleDone`, inače program padne.
- **Program mora da radi bez administratora** (korisnik je to tražio za 3.2). Ništa novo ne sme da ga traži pri pokretanju. Zauzet port i folder bez dozvole za pisanje ne smeju da ga spreče da se upali.
- Da li se program pokreće sa Windowsom zna samo Windows, a ne `config.json`: ključ Run, ili Task Scheduler ako je uključeno kao administrator. Nikad oba. Novi argument u toj komandi ne dodaj, jer bi prethodna verzija posle povratka na nju pala na njemu.
- `node.ln` je nil kad port nije dobijen.
- Običan program ne vidi unos u prozorima koji rade kao administrator (`win.Stronger`). To ne može da se reši bez administratora, samo da se kaže (`warnStronger`).
- VPN se samo prepoznaje (`throughVPN`), ne zaobilazi se. Pravila GlobalProtect-a i računara postavlja onaj ko ih održava.
- Izgled prozora: monitori su boje korisnika, pa tekst na njima uvek koristi `--ink-me` i `--ink-guest`, koje se računaju iz boje.
- Program iz foldera `nova` ne pokreći pre nego što korisnik klikne **Ažuriraj**. Podaci o njemu se čitaju iz `verzija.json`.
- Poster je SVG 800x800 bez skripti, animiran CSS-om. Boje se pišu kao `{me}`, `{guest}`, `{bg}`, `{ink}`, `{inkme}` i `{inkguest}`, a podlogu bira `paint` u `changelog.json` (`me`, `guest` ili `black`). Prikazuje se samo kao slika, jer može da stigne sa drugog računara.
- Tajmer za krugove (`circles.go`) radi samo dok se prečica drži. `arbiter.noteSee` guta slovo A dok je pritisnuto, i pošto se Ctrl pusti, da se ne otkuca.
- Prečice koje se drže moraju da mogu levom rukom, jer desna drži miš. Ctrl+Alt+Space ne koristi, jer ga koristi Claude aplikacija.
- Posteri u Verzijama sami smanje broj (`settle`) kad je spisak duži, pa najviše pet stavki staje. Crna podloga postera je `#262a33`, da se vidi i na tamnoj podlozi.
- Izgled proveri i u najmanjoj veličini: 900×640 za oba prozora, sa zamenjenim stranama i u tamnoj temi.
- U Podešavanjima `flood` prvo pusti boju preko monitora, pa tek onda `paint` promeni podlogu. Umanjeni posteri u Verzijama su zamrznuti (`frozen`), jer bi osam animacija trošilo više od velike.
- Na monitorima svako ima svoj red: imena gore, miševi između `view.top` i `view.foot`, fajlovi na dnu. **Ništa što se pomera ne sme da pređe preko teksta ili kontrole.** Na to se korisnik izričito žalio. Isto važi za panel. Ko menja monitor, ide preko mosta.
- Svaka animacija mora nešto da objasni. Novo podešavanje zato dobija i svoj deo u `acts`. **Kad prozor nije ispred, ili ga niko ne dira 40 s (Verzije 20 s), sve mora da miruje** (`rest`), a program mu se javlja jednom u sekundi (`/pace`). Verzija 2.0 je bez toga trošila 15% procesora. Svaka nova beskonačna animacija mora u pravilo `.resting`.
- `awaitClick` čeka da kliknuti prozor dođe napred pre nego što se zapamti čiji je. Bez toga sva slova odu u pogrešan prozor kad je on spor. Za to vreme `GetForegroundWindow` vraća 0, i to ne znači da se prozor promenio.
- `ForegroundLockTimeout` mora da bude 0 dok program radi. Windows to odbije programu koji se sam pokrenuo (posle ažuriranja ili sa Windowsom), a primi ga posle jednog neutralnog tastera, pa `SetForegroundLockTimeout` radi i to. Test za to ima smisla samo ako je vrednost 200000 pre nego što se program pokrene.
- Spisak kopiranog i poruke nikad ne uzimaju fokus, jer on može da pripada drugom korisniku.
- Ono što stigne sa drugog računara otvara pomoćni proces `-drag`, a nikad glavni, jer bi se inače otvorilo kao administrator. Programi se ne pokreću (`runsCode`), nego se samo pokažu.
- `clipPart` vrste `partSecret` znači „ne pamti“. Lozinka ne sme u istoriju ni na jednom računaru, a u prozor ide samo početak teksta.
- `-guard` pokreće stari `.exe.old`. Zato `-guard`, `-took` i `-config` moraju da ostanu isti.
- U PowerShell-u naši navodnici „ “ unutar običnih dvostrukih prekidaju tekst. Za izmene fajlova koristi jednostruke ili alat Edit.
- Potpis verzije koristi ključ izveden iz `key`, sa oznakom `"crosshare release v1"`. Ako se oznaka promeni, stari programi odbijaju nove verzije. Isto važi za polja `note` i `sig` i za imena `izdanje.json`, `crosshare.exe` i `v<broj>` na strani Releases.
- `readFrameInto` ponovo koristi istu memoriju za `msgData`, pa sadržaj te poruke ne sme da se čuva posle obrade.
- Panel se crta oko 60 puta u sekundi dok je otvoren. Donji deo se crta samo kad se promeni ono što prikazuje (`stillKey`).
- Između stranica prozora prelazi se sa `location.replace`, jer stranica sa istorijom ne može sama da zatvori prozor.
- Stranica podešavanja ne učitava ništa sa interneta. Zahtevi bez tokena ili sa drugim `Host` moraju da budu odbijeni.
- Tekst `"crossshare identity v1"` u `link.go` namerno ima staro ime. Ako se promeni, verzije sa istim ključem odbijaju jedna drugu.
- Bez novih zavisnosti: Win32 pozivi se dodaju u `internal/win`.
- Komentari u kodu su na engleskom, a poruke korisniku na srpskom (latinica).

Odluke korisnika koje ne treba menjati bez pitanja:

- Istovremeni rad oba korisnika je suština programa. Ne žrtvuj ga zbog jednostavnosti.
- Prenosi se samo slika prozora koji korisnik sam prevuče, nikad ceo ekran. Kad ništa nije prevučeno, to ne sme ništa da troši.
- Prihvaćeno ograničenje: dok jedan drži dugme miša, drugi čeka.
- Program na internetu radi samo jedno: sa GitHub-a preuzima nove verzije (korisnik je to tražio za 2.0). Ne šalje ništa o korisniku ni o računaru, a gledanje može da se isključi (`online_updates`).
- Izgled treba da bude **čist** i svoj, ne obična kontrolna tabla (za 3.0 je korisnik tražio „lepše i više clean“). Drži se postojećeg jezika: mirna svetla ili tamna podloga, jedna kartica, dva monitora u bojama korisnika sa mostom između, Bahnschrift samo za imena i velike brojeve, miš kao znak. Boje korisnika idu samo tamo gde nešto pripada nekome. Novi izgled uvek pogledaj na slici pre nego što kažeš da je gotov.

## Izgradnja i provera

Sve se pokreće iz `dev/program/`:

```powershell
gofmt -l .
go vet ./...
go test .
go build -trimpath -ldflags "-s -w -H windowsgui" -o crosshare.exe .
```

`go test .` je bezbedan dok korisnik radi. Traje oko 25 s, pa ga ubrzaj: izgradi test jednom (`go test -c`) i pusti dve grupe istovremeno, sa `-test.run` i `-test.skip`. Merenja kašnjenja i testove na desktopu ne puštaj istovremeno ni sa čim, jer računar ima samo dva jezgra (Celeron G5905T, UHD 610) i brojevi više ne važe. Sledećih pet **pomera miš i kuca**, pa pitaj korisnika pre pokretanja i reci mu da ne dira računar:

```powershell
$env:CROSSHARE_DESKTOP_TEST='1'; go test -count=1 -v -run TestDesktop .       # oko 30 s
$env:CROSSHARE_DESKTOP_TEST='1'; go test -count=1 -v -run TestDragDesktop .   # oko 6 s, prevlačenje fajlova
$env:CROSSHARE_DESKTOP_TEST='1'; go test -count=1 -v -run TestWindowDesktop . # oko 10 s, prevlačenje prozora
$env:CROSSHARE_DESKTOP_TEST='1'; go test -count=1 -v -run TestShortcutsDesktop . # prečice, otvara Edge i Explorer
$env:CROSSHARE_BENCH='1'; go test -count=1 -v -run TestBench .            # oko 40 s
```

Dve grupe običnih testova istovremeno:

```powershell
go test -c -o "$env:TEMP\cs.exe" .
$g='BothSides|Window|Drag|Autostart|Explorer|Helper'
$a=Start-Process "$env:TEMP\cs.exe" '-test.count=1',"-test.run=$g" -NoNewWindow -PassThru; $b=Start-Process "$env:TEMP\cs.exe" '-test.count=1',"-test.skip=$g" -NoNewWindow -PassThru; $a.WaitForExit(); $b.WaitForExit()
go test -count=1 ./internal/win
```

Test za ispravljenu grešku vredi samo ako **pada sa starim kodom**. Proveri to pre nego što kažeš da je greška rešena. Testovi za kucanje i za fokus su tek iz drugog i trećeg pokušaja zaista hvatali grešku.

Izgled može da se gleda bez pokretanja programa, sa izmišljenim podacima. Najlakše skriptom, koja slika u pravom pokretu, i u tamnoj temi (`-Tamno`):

```powershell
powershell -ExecutionPolicy Bypass -File ..\tools\slikaj.ps1 -Koraci koraci.json -Rezim calm -Sirina 900 -Visina 640
```

Koraci su opisani na vrhu skripte, na primer `[{"js":"choose('prelaz')","wait":1800,"file":"prelaz.png"}]`. Sačekaj oko 2,5 s da prođe ulaz, a za ponudu nove verzije oko 7 s. Na slikama za GitHub ime računara zameni sa Ana.

Za gledanje uživo pokreni pregled. Ispiše adresu, a završi se oko minut pošto se stranica zatvori:

```powershell
$env:CROSSHARE_UI_PREVIEW='1'; go test -count=1 -timeout 0 -v -run TestSettingsPreview .
```
`TestDesktop` ponekad padne na `CSChrome=wheel11`: Chrome jedan korak točkića prebroji kao dva. To nije greška programa. Ako padnu samo slučajevi lokalne osobe (`local 5/15`), verovatno je neko dirao miš: `TestDesktop` na kraju ispiše koliko je puta to primetio, pa ga ponovi. `CROSSHARE_UI_PREVIEW=alone` prikazuje prozor bez veze, `calm` bez fajlova i ažuriranja, a `versions` prozor Verzije. U skrivenom panelu pregledača animacije stoje, pa ga za proveru pokreta prvo prikaži.

Prozor koji program otvara iznutra je veliki oko 1184×841.

Ažuriranje pravog programa se proba sa `-ldflags "-X main.build=1000"` (stariji) i `2000` (noviji).

Pokreni testove na desktopu posle izmena u `arbiter.go`, `drag.go`, `mirror.go`, `mirror_helper.go`, `hook.go`, `clipboard.go`, `overlay.go` ili `internal/win`. Ne koristi F1 i F2 u testovima, jer ih AutoHotkey skripta na ovom računaru pretvara u klikove.

Probna i stabilna verzija ne mogu da rade u isto vreme (ista instanca i isti port). Za ručnu probu korisnik prvo zaustavi stabilnu, pa iz korena pokrene:

```powershell
.\dev\program\crosshare.exe -config .\config.json
```

Kad sam probaš pravi program:

- Prvo proveri da korisnikov `crosshare.exe` ne radi. Ako radi, ne gasi ga, nego pitaj.
- Napravi privremeni config van projekta, sa drugim portom, izmišljenim ključem i `"discover": false`, da se ne poveže na pravi drugi računar.
- Ako probni proces ugasiš nasilno, vrati `ForegroundLockTimeout` (`SystemParametersInfo` 0x2001) na vrednost od pre probe. Program to inače radi pri gašenju. Dok radi korisnikov program, ta vrednost treba da bude 0, a Windows je posle ponovnog pokretanja vrati na 200000.
- Windows firewall na ovom računaru dozvoljava dolazne veze za program u korenu. Za probni u `dev\program` nemoj na to da računaš. Probna verzija zato mora sama da se poveže na drugi računar.

## Održavanje dokumentacije

U istom komitu sa izmenom koda ažuriraj i:

- **README.md** kad se promeni nešto što korisnik vidi: ponašanje, prečice, polja u `config.json`, ograničenja, koraci za pokretanje.
- **CLAUDE.md** kad se doda, obriše ili preimenuje fajl, promeni komanda, tok rada ili pravilo, ili kad korisnik donese odluku koja važi i ubuduće.

Piši samo ono što je provereno u kodu. Ne vodi istoriju izmena u ovim fajlovima, za to služi git.
