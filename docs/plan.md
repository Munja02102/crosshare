# Gde smo stali i šta je sledeće

Kad se nešto završi, obriši ga odavde i opiši u README.md i CLAUDE.md.

## Gde smo stali (1.1.2027.)

- Verzija **3.2** (rad bez administratora) je u grani `main` i na strani Releases, ali **bez potpisa** (`izdanje.json`) i bez oznake Latest, jer je objavljena sa računara na kom nema korisnikovog `config.json`. Zato se preuzima ručno, a programi sami i dalje vide 3.1. `release.ps1 -GitHub` za nju više ne radi, jer oznaka `v3.2` postoji. Da se završi: na računaru sa pravim `config.json` preuzmi **baš taj** `crosshare.exe` sa strane v3.2, pokreni `crosshare.exe -sign izdanje.json -config config.json`, dodaj `izdanje.json` na izdanje v3.2, pa ga tek onda označi kao Latest. Grana `dev` na GitHub-u zaostaje, jer je korisnik tražio da se šalje samo `main`.
- Poslednja potpisana verzija je **3.1**.
- Na računaru na kom se razvija radi 3.1. Korisnikov drug je na drugom računaru i ažurira se sam, sa GitHub-a. Koju verziju ima nije potvrđeno.
- Verzija 2.2 je bila samo proba da drug prvi povuče verziju sa GitHub-a. Korisnik nije javio kako je prošla.
- Stari repozitorijum `crosshare-verzije` je obrisan. Verzija 2.0 je tamo gledala, pa računar koji je ostao na 2.0 novu verziju dobija samo preko drugog računara ili ručno.
- Ostalo je korisniku, ako želi: opis **About** na strani GitHub-a. Predlog: „Dva računara, dva miša, jedan sto. Za Windows.“

## Još nije potvrđeno na dva prava računara

Sve ovo prolazi u testovima na jednom računaru. Korisnik još nije izričito javio da radi na oba:

- 3.2 uz uključen GlobalProtect, i paljenje sa Windowsom bez administratora posle prave prijave. Testovi na desktopu za 3.2 nisu pušteni
- prečice Ctrl+Alt+S, W i C, i spisak kopiranog
- kucanje u isto vreme posle popravke iz 3.0 (`awaitClick`) i 3.1 (fokus)
- povratak na staru verziju ako nova padne. Važi za ažuriranja sa 3.0 na novije, a u pravom programu nikad nije bilo pada na kom bi se videlo
- Ctrl+Alt+S u Chrome-u i Firefoxu. Na desktopu je proban samo Edge
- potrošnja otvorenog prozora Podešavanja ili Verzije dok je iza drugih. Izmereno je oko 1% u probnom Edge-u, a u 2.0 je pravi prozor trošio 15%. Program sam troši oko 0,1–0,3%
- da se računari sami nađu u mreži, da drugi povuče verziju preko veze, i pauza
- prevlačenje prozora: ukupno kašnjenje, drugi računar bez Intelove karte, monitori različite veličine teksta

Koliko je 3.1 ubrzala smenjivanje prozora nije mereno (`TestBench` pomera miš oko 40 s).
## Ideje koje su predložene, a nisu izabrane

- **Prevučeni prozori i u panelu.** Spisak sa dugmetom Vrati za sada postoji samo u Podešavanjima.
- **Fajlovi u istoriji kopiranog.** Za sada su na spisku samo tekst i slike.

## Prebacivanje programa na drugi računar

Pokrenut program ne može da se preseli: njegova memorija, otvoreni fajlovi i veza sa grafičkom kartom ostaju na računaru na kom je pokrenut. Sa dva monitora na jednom računaru program se i ne seli, samo se njegova slika crta na drugom mestu. Zato postoje dva puta. Drugi, živa slika prozora, napravljen je u verziji 1.7 (`mirror.go`).

### Predaja, bez slike

Napravljeno u verziji 3.0 kao Ctrl+Alt+S (`send.go`). Prenosi stranicu, fajl ili folder, ali ne i dokument iz programa kao što je Word: za to bi morao da zna koji je fajl u njemu otvoren.

### Šta može da se doda preslikanom prozoru

- **Da se ne vidi na svom računaru.** Prozor mora da bude na nekom ekranu, pa treba još jedan, nevidljiv: HDMI utikač koji glumi monitor ili drajver za virtuelni monitor. Drajver kvari „jedan .exe, bez instalacije“. Arbiter bi morao da razlikuje pravi ekran od `VirtualScreen()`.
- **Zvuk** na računaru na kom se prozor gleda. Predloženo korisniku 29.12.2026, nije izabrao. Prvo treba proveriti da li može sa dovoljno malim kašnjenjem.
- **Rad u svom prozoru dok je gost na tvom računaru.** Sada je mesto gosta u arbiteru samo jedno.