# Šta je sledeće

Ništa odavde još nije napravljeno. Kad se nešto završi, obriši ga odavde i opiši u README.md i CLAUDE.md.

## Još nije potvrđeno na dva prava računara

Korisnik je 29.12.2026. javio da program radi, ali bez pojedinosti. Ovo još nije izričito potvrdio na oba računara:

- da se računari sami nađu u mreži
- da drugi računar povuče novu verziju preko veze
- pauza
- preuzimanje verzije sa GitHub-a (Releases, od 2.1) na oba računara
- sve iz verzije 3.0: prečice Ctrl+Alt+S, W i C, spisak kopiranog, povratak posle pada
- da li je greška u kucanju zaista nestala. Verovatan uzrok je popravljen (`awaitClick`)
- prevlačenje prozora: ukupno kašnjenje, drugi računar bez Intelove karte, monitori različite veličine teksta

## Ideje koje su predložene, a nisu izabrane

- **Prevučeni prozori i u panelu.** Spisak sa dugmetom Vrati za sada postoji samo u Podešavanjima.
- **Fajlovi u istoriji kopiranog.** Za sada su na spisku samo tekst i slike.

## Prebacivanje programa na drugi računar

Pokrenut program ne može da se preseli: njegova memorija, otvoreni fajlovi i veza sa grafičkom kartom ostaju na računaru na kom je pokrenut. Sa dva monitora na jednom računaru program se i ne seli, samo se njegova slika crta na drugom mestu. Zato postoje dva puta. Drugi, živa slika prozora, napravljen je u verziji 1.7 (`mirror.go`).

### Predaja, bez slike

Napravljeno u verziji 3.0 kao Ctrl+Alt+S (`send.go`). Prenosi stranicu, fajl ili folder, ali ne i dokument iz programa kao što je Word: za to bi morao da zna koji je fajl u njemu otvoren.
### Šta može da se doda preslikanom prozoru

- **Da se ne vidi na svom računaru.** Prozor mora da bude na nekom ekranu, pa treba još jedan, nevidljiv: HDMI utikač koji glumi monitor ili drajver za virtuelni monitor. Drajver kvari „jedan .exe, bez instalacije“. Arbiter bi morao da razlikuje pravi ekran od `VirtualScreen()`.
- **Zvuk** na računaru na kom se prozor gleda.
- **Rad u svom prozoru dok je gost na tvom računaru.** Sada je mesto gosta u arbiteru samo jedno.