# CrosShare: uputstvo za Claude

Program za Windows (Go, samo standardna biblioteka) sa kojim dva korisnika istovremeno rade na dva računara jedan pored drugog. Šta radi i kako se koristi piše u [README.md](README.md). Korisnik piše na srpskom, latinicom; odgovaraj isto tako.

## Dve kopije projekta

Korisnik svakodnevno koristi program, pa se na njemu radi u odvojenoj kopiji:

| Folder | Grana | Čemu služi |
|---|---|---|
| koren projekta | `main` | Stabilna verzija. Odavde korisnik pokreće `crosshare.exe`, i ovde je njegov `config.json`. |
| `dev/` | `dev` | Git worktree. **Sve izmene i probna izgradnja idu ovde.** |

Pravila:

1. Menjaj fajlove samo u `dev/` i tamo komituj, u malim celinama. U korenu ne menjaj kod.
2. U `main` spajaj tek kad korisnik kaže da je nova verzija dobra: `git merge --ff-only dev` iz korena.
3. `crosshare.exe` izgradi **posle** komita. Verzija programa je vreme komita, a izgradnja sa nesačuvanim izmenama nema verziju i ne nudi se drugom računaru.
4. `crosshare.exe` u korenu zameni samo uz dogovor sa korisnikom. Dok program radi, Windows ne da da se fajl prepiše. Ne gasi program sam, nego zamoli korisnika (desni klik na ikonu, pa **Zaustavi**).
5. Ako `dev/` ne postoji, napravi ga iz korena: `git worktree add dev dev`.
6. `config.json` sadrži tajni ključ. Nikad ga ne komituj, ne kopiraj u odgovore i ne ispisuj `key`.
7. Projekat nema remote. Ne postavljaj ga na internet bez izričitog zahteva. Autor komitova je lokalni (`ucenik@localhost`), pa pre prvog slanja pitaj korisnika koje ime i adresu želi.

Worktree koristi relativne putanje, pa preimenovanje foldera projekta ne kvari git.

## Struktura

| Fajl | Sadržaj |
|---|---|
| `main.go` | Ulaz, argumenti `-config`, `-viewer`, `-drag`, `-restarted`, `-settings` i `-version`, jedna instanca, gašenje i ponovno pokretanje posle izmene veze. |
| `node.go` | `config.json` i `node`, koji povezuje sve delove. Prijem poruka (`node.frame`) i fajlovi preko `prefetch_mb`. |
| `settings.go`, `settings.html` | Prozor Podešavanja: lokalni HTTP server (127.0.0.1, token) i stranica u Edge prozoru. |
| `autostart.go` | Pokretanje sa Windowsom kroz Task Scheduler (zadatak `CrosShare`). |
| `update.go` | Ažuriranje starijeg računara preko veze: ponuda, prijem, provera i zamena `.exe` fajla. |
| `discover.go` | Pronalaženje drugog računara u mreži (UDP poziv potpisan ključem). |
| `arbiter.go` | Srce programa: čiji je fokus, čiji je pravi kursor, redovi čekanja i prelazak preko ivice. |
| `drag.go` | Prevlačenje fajlova: pomoćni proces (`-drag`) sa pravima Explorera, razgovor sa njim i čitanje velikih fajlova u delovima. |
| `hook.go` | Low-level hook za miš i tastaturu, prosleđuje unos arbiteru. |
| `link.go` | Mreža: TLS 1.3, dve TCP veze (unos, pa clipboard i fajlovi), izbor sesije, format poruka. |
| `clipboard.go` | Praćenje i postavljanje clipboard-a. |
| `files.go` | Ponuda, slanje i prijem fajlova, provera putanja. |
| `overlay.go` | Kursori u boji, sa imenom ili brojem fajlova. |
| `tray.go` | Ikona pored sata i meni. |
| `console.go` | Konzola sa porukama. To je drugi proces istog programa (`-viewer`). |
| `internal/win/` | Win32 pozivi: `win.go` (unos, fokus, prozori, hook), `desktop.go` (clipboard, slojeviti prozori), `shell.go` (ikona, meni, konzola), `ole.go` (COM za prevlačenje), `priority.go`. |
| `tools/probe/` | Zaseban alat koji meri koliko brzo fokus može da se prebacuje. |
| `docs/plan.md` | Plan za prebacivanje programa na drugi računar. Pročitaj ga pre rada na tome. |
| `link_test.go` | Testovi mreže, fajlova, podešavanja i ivice. Ne diraju miš. |
| `settings_test.go` | Testovi podešavanja, veličine kursora i ponovnog pokretanja. Ne diraju miš. |
| `discover_test.go`, `update_test.go` | Testovi pronalaženja, ažuriranja i pauze. Ne diraju miš. |
| `autostart_test.go` | Pravi zadatak pod drugim imenom, pokreće ga i briše. |
| `drag_test.go`, `internal/win/ole_test.go` | Testovi prevlačenja bez miša; fajlovi se daju pravom Exploreru. |
| `desktop_test.go`, `drag_desktop_test.go`, `bench_test.go` | Test na pravom desktopu i merenje kašnjenja. **Pomeraju miš i kucaju.** |

## Na šta paziti u kodu

- Hook nit mora da bude brza: ništa što čeka mrežu ili disk ne sme u `physical*` metode. Slanje ide kroz red (`wire.post`).
- `arbiter.run` je jedini koji sme da poziva `deliver`, `takeFocus`, `takeCursor` i ostale metode za isporuku. Komentar „The caller holds mu“ shvati doslovno.
- Ako se promeni format poruka u `link.go`, povećaj `protocolVersion`. Tada novi `.exe` mora na oba računara, pa to reci korisniku.
- Poruke `msgVersion`, `msgProgramAsk` i `msgProgram`, okvir poruke, prvih 35 bajtova `hello` i polja `program` **nikad ne menjaj**. Preko njih se ažuriraju i računari sa različitim `protocolVersion` (`session.odd`).
- Nova vrsta poruke koju stara verzija sme da preskoči (kao `msgLook`) ne traži novi `protocolVersion`, jer `node.frame` preskače nepoznate.
- Novo polje u `config` traži: podrazumevanu vrednost u `defaultConfig`, proveru u `check`, polje u `settings.html`, red u README.md i odluku da li se primenjuje odmah (`node.apply`) ili traži ponovno pokretanje (`settings.save`).
- Prevlačenje radi pomoćni proces, jer Windows ne pušta fajlove iz Explorera u administratorski program. Glavni proces samo pritiska i pušta dugme. Pre puštanja dugmeta `settle` čeka da prozor ispod miša prihvati fajlove, a `jiggle` pomera miš za piksel, jer Windows bez pomeranja ne nastavlja prevlačenje.
- Pre otpuštanja dugmeta gosta koji nosi fajlove mora da se pozove `unhand`, inače fajlovi padnu gde se miš zatekne (`arbiter.release` to radi sam).
- COM objekte u `ole.go` drži mapa `alive`. Sve iz tog fajla radi na jednoj niti koja je pozvala `OleInit`. Ako se ta nit gasi pre procesa, prvo mora `OleDone`, inače program padne.
- Da li se program pokreće sa Windowsom zna samo Task Scheduler, a ne `config.json`. Ključ Run ne odgovara, jer ne može da pokrene program kao administrator.
- Izgled prozora: polovine su boje korisnika, pa tekst uvek koristi `--ink-me` i `--ink-guest`, koje se računaju iz boje.
- Stranica podešavanja ne učitava ništa sa interneta. Zahtevi bez tokena ili sa drugim `Host` moraju da budu odbijeni.
- Tekst `"crossshare identity v1"` u `link.go` namerno ima staro ime. Ako se promeni, verzije sa istim ključem odbijaju jedna drugu.
- Bez novih zavisnosti: Win32 pozivi se dodaju u `internal/win`.
- Komentari u kodu su na engleskom, a poruke korisniku na srpskom (latinica).

Odluke korisnika koje ne treba menjati bez pitanja:

- Istovremeni rad oba korisnika je suština programa. Ne žrtvuj ga zbog jednostavnosti.
- Nema prenosa slike ekrana.
- Prihvaćeno ograničenje: dok jedan drži dugme miša, drugi čeka.

## Izgradnja i provera

Sve se pokreće iz `dev/`:

```powershell
gofmt -l .
go vet ./...
go test .
go build -trimpath -ldflags "-s -w -H windowsgui" -o crosshare.exe .
```

`go test .` je bezbedan dok korisnik radi. Sledeća tri **pomeraju miš i kucaju**, pa pitaj korisnika pre pokretanja i reci mu da ne dira računar:

```powershell
$env:CROSSHARE_DESKTOP_TEST='1'; go test -count=1 -v -run TestDesktop .       # oko 30 s
$env:CROSSHARE_DESKTOP_TEST='1'; go test -count=1 -v -run TestDragDesktop .   # oko 6 s, prevlačenje fajlova
$env:CROSSHARE_BENCH='1'; go test -count=1 -v -run TestBench .            # oko 40 s
```

Izgled Podešavanja može da se gleda bez pokretanja programa, sa izmišljenim podacima. Ispiše adresu, a završi se oko minut pošto se stranica zatvori:

```powershell
$env:CROSSHARE_UI_PREVIEW='1'; go test -count=1 -timeout 0 -v -run TestSettingsPreview .
```

`TestDesktop` ponekad padne na `CSChrome=wheel11`: Chrome jedan korak točkića prebroji kao dva. To nije greška programa. `CROSSHARE_UI_PREVIEW=alone` prikazuje prozor bez veze.

Ažuriranje pravog programa se proba sa `-ldflags "-X main.build=1000"` (stariji) i `2000` (noviji).

Pokreni testove na desktopu posle izmena u `arbiter.go`, `drag.go`, `hook.go`, `clipboard.go`, `overlay.go` ili `internal/win`. Ne koristi F1 i F2 u testovima, jer ih AutoHotkey skripta na ovom računaru pretvara u klikove.

Probna i stabilna verzija ne mogu da rade u isto vreme (ista instanca i isti port). Za ručnu probu korisnik prvo zaustavi stabilnu, pa iz korena pokrene kao administrator:

```powershell
.\dev\crosshare.exe -config .\config.json
```

## Održavanje dokumentacije

U istom komitu sa izmenom koda ažuriraj i:

- **README.md** kad se promeni nešto što korisnik vidi: ponašanje, prečice, polja u `config.json`, ograničenja, koraci za pokretanje.
- **CLAUDE.md** kad se doda, obriše ili preimenuje fajl, promeni komanda, tok rada ili pravilo, ili kad korisnik donese odluku koja važi i ubuduće.

Piši samo ono što je provereno u kodu. Ne vodi istoriju izmena u ovim fajlovima, za to služi git.
