# Šta je sledeće

Ništa odavde još nije napravljeno. Kad se nešto završi, obriši ga odavde i opiši u README.md i CLAUDE.md.

## Još nije potvrđeno na dva prava računara

Radi u testovima i u pravom programu na jednom računaru, ali korisnik još nije javio da je probao na oba:

- da se računari sami nađu u mreži
- da drugi računar povuče novu verziju preko veze
- pauza

## Odložio korisnik

- **Pošalji na drugi ekran.** Prečica koja stranicu, dokument ili folder otvori na drugom računaru. Korisnik je rekao „to ćemo kasnije“. Isto je što i „Predaja“ niže.

## Ideje koje su predložene, a nisu izabrane

- **„Vidi ovo“.** Dok se drži prečica, oko miša na drugom ekranu idu krugovi u boji korisnika.
- **Istorija kopiranog** sa oba računara, samo u memoriji. Preskače ono što menadžeri lozinki označe kao privatno.
- **Preuzimanje verzija sa interneta** (GitHub), za kad računari nisu u istoj mreži. Traži nalog korisnika i njegov izričit pristanak.

## Prebacivanje programa na drugi računar
Pokrenut program ne može da se preseli: njegova memorija, otvoreni fajlovi i veza sa grafičkom kartom ostaju na računaru na kom je pokrenut. Sa dva monitora na jednom računaru program se i ne seli, samo se njegova slika crta na drugom mestu. Zato postoje dva puta.

### A. Predaja, bez slike

Prozor se gurne preko ivice, a drugi računar otvori isto: stranicu u pregledaču, dokument ili folder. Fajl se pre toga prenese postojećim putem.

- Trošak je zanemarljiv, a program posle radi punom brzinom drugog računara.
- Ne prenosi nesačuvane izmene, prijave na sajtove, igre ni programe koje drugi računar nema.
- Može u Go-u.

### B. Preslikan prozor

Korisnik je 28.12.2026. tražio plan za ovo, sa prenosom slike. Izrada još nije odobrena. Kad bude, u CLAUDE.md zameni odluku „Nema prenosa slike ekrana“ sa „Prenosi se samo slika prozora koji korisnik sam prevuče, nikad ceo ekran“, i ispravi istu rečenicu u README.md.

Prozor se uhvati za naslov i gurne preko ivice. Program ostaje na računaru A, a B pokazuje njegovu živu sliku u svom prozoru i vraća klikove i kucanje.

#### Izmereno

Probni program u čistom Go-u, na ovom računaru (Celeron G5905T, dva jezgra, UHD 610, Windows 10 19045), prozor 1600×900:

| | Rezultat |
|---|---|
| Hvatanje (`Windows.Graphics.Capture`) | oko 60 slika u sekundi, 2–4% jednog jezgra |
| Hvatanje i H.264 na grafičkoj karti (Quick Sync) | 57–60 slika u sekundi, 11–15% jednog jezgra |
| Kompresija jedne slike | obično 9–13 ms, najsporijih 5% do 25 ms |
| Protok za tekst koji se pomera | 6–7 Mbit/s u režimu kvaliteta 70 |
| Potpuno pokriven prozor | slika je živa, i u Edge-u |
| Prozor ceo van ekrana | slike stižu, ali je sadržaj zamrznut |
| Prozor sa `WS_EX_NOACTIVATE` | `CreateForWindow` ga odbija |

Rust nije potreban. Nije mereno: dekodiranje i prikaz na B, ukupno kašnjenje (procena 35–55 ms), drugi računar, meniji i dijalozi.

Za izradu:

- Ulaz u koder je NV12, a pretvara ga `VideoProcessorBlt`. Koder je asinhron i prvi `ProcessOutput` vrati `MF_E_TRANSFORM_STREAM_CHANGE`; tada se izlazni tip postavi ponovo.
- Podrazumevani režim kodera popunjava zadati protok i kad slika miruje. Treba uključiti režim kvaliteta.
- Slike su stizale 60 puta u sekundi i kad se prozor nije menjao, pa iste slike moramo sami da preskočimo. Poređenje cele slike na procesoru je radilo, uz ukupno 20–30% jednog jezgra.

#### Kako radi

1. **Hvatanje prozora.** `physicalMove` već zove `catch` kad se gura ivica sa pritisnutim levim dugmetom. Tu se prvo pita `GetGUIThreadInfo` da li se pomera prozor (`GUI_INMOVESIZE`); ako ne, traže se fajlovi kao do sada.
2. **Prelazak.** Pre puštanja dugmeta pomeranje se prekida (Esc), pa se prozor na A vrati gde je bio i Windows ga ne zalepi uz ivicu. Osoba prelazi preko `goAway`, a na B se slika pojavi pod mišem i prati ga dok se dugme ne pusti.
3. **Prozor na B** ima traku u boji vlasnika sa imenom i dugmetom **Vrati**. Traka služi za pomeranje. Zatvaranje vraća prozor, a ne gasi program.
4. **Unos.** Prozor na B prima miš i tastaturu od koga god, a poruke idu na A kao unos gosta u postojeći arbiter. Pre klika A podigne prozor i proveri da je baš on ispod te tačke. Pomeranje bez klika šalje se samo dok prozor nije pokriven.
5. **Vraćanje.** Gurni sliku nazad preko ivice ili klikni **Vrati**. Ako veza pukne, prozor je i dalje na A i ništa nije izgubljeno.

#### Gde je prozor na A

Mora da ostane na ekranu, jer se van njega zamrzne i ne može da se klikne. Zato stoji iza ostalih prozora, a kad neko klikne u njegovu sliku, iskoči napred. To je glavni kompromis.

Bez kompromisa može samo sa još jednim, nevidljivim monitorom na A: ili HDMI utikač koji glumi monitor, ili drajver za virtuelni monitor. Drajver kvari „jedan .exe, bez instalacije“. Oba traže da arbiter razlikuje pravi ekran od `VirtualScreen()`. Odluka se donosi posle faze 3.

#### Delovi

| Fajl | Posao |
|---|---|
| `internal/win/capture.go` | D3D11, hvatanje prozora |
| `internal/win/video.go` | H.264 koder i dekoder, prikaz |
| `mirror.go` | Pomoćni proces (`-mirror`), kao `-drag`, da greška grafičkog drajvera ne obori ceo program |
| `link.go` | Treća TCP veza samo za sliku, da ne čeka fajlove i ne usporava unos |
| `arbiter.go` | Prepoznavanje prozora na ivici, nošenje, unos iz slike |

Treća veza se otvara tek kad drugi računar novom porukom javi da ume da primi prozor. Stara verzija tu poruku preskače, pa `protocolVersion` ostaje isti. Slike se ne gomilaju: dok B ne potvrdi prethodne, nova se ne kodira.

#### Faze

1. **Slika od početka do kraja, na jednom računaru.** Dekodiranje, prikaz, ukupno kašnjenje, i proba koji meniji i dijalozi mogu da se hvataju. Ako je kašnjenje preko 80 ms ili procesor preko 40% jednog jezgra, stati i razgovarati.
2. **Samo gledanje, dva računara.** Prevlačenje preko ivice, treća veza, vraćanje, prekid veze.
3. **Rad u prozoru.** Miš, tastatura, točkić, oblik kursora. Testovi na desktopu za oba korisnika istovremeno.
4. **Meniji i dijalozi.** To su zasebni prozori, pa se svaki prenosi posebno. Oni koje Windows ne da da se uhvate seku se iz slike ekrana, samo dok su na vrhu. Bez ovoga verzija ne ide korisniku.
5. **Završno.** Promena veličine, traka i izgled, uključivanje u Podešavanjima, README, poster, nova verzija.

#### Ograničenja koja ostaju

- Zvuk ostaje na A. Zaštićen video (Netflix) biće crn. Igre nisu cilj.
- Windows 10 crta žuti okvir oko prozora na A dok se hvata. Isključivanje postoji tek od builda 20348.
- Prozor na A ne sme da se minimizuje. Računar A mora da radi i da bude otključan.
- Dok jedan drži dugme miša, drugi čeka, kao i do sada.
- Ako su osobe zamenile mesta, vlasnik u prvoj verziji sliku samo gleda, jer je mesto gosta na A zauzeto.

### Odnos A i B

Predaja (A) i dalje je bolja za stranice i dokumente, jer posle nema ni kašnjenja ni troška. Preslikan prozor (B) radi za sve ostalo. Mogu da postoje zajedno: prevlačenje preslikava, a prečica predaje.
