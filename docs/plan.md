# Šta je sledeće

Ništa odavde još nije napravljeno. Kad se nešto završi, obriši ga odavde i opiši u README.md i CLAUDE.md.

## Još nije potvrđeno na dva prava računara

Korisnik je 29.12.2026. javio da program radi, ali bez pojedinosti. Ovo još nije izričito potvrdio na oba računara:

- da se računari sami nađu u mreži
- da drugi računar povuče novu verziju preko veze
- pauza
- preuzimanje verzije sa GitHub-a (Releases, od 2.1) na oba računara
- prevlačenje prozora: ukupno kašnjenje, drugi računar bez Intelove karte, monitori različite veličine teksta

## Odložio korisnik

- **Pošalji na drugi ekran.** Prečica koja stranicu, dokument ili folder otvori na drugom računaru. Korisnik je rekao „to ćemo kasnije“. Isto je što i „Predaja“ niže.

## Ideje koje su predložene, a nisu izabrane

- **Prečica za prozor.** Pošalje prozor u kom radiš na drugi računar i vrati ga, bez prevlačenja.
- **Prevučeni prozori i u panelu.** Spisak sa dugmetom Vrati za sada postoji samo u Podešavanjima.
- **Istorija kopiranog** sa oba računara, samo u memoriji. Preskače ono što menadžeri lozinki označe kao privatno.

## Prebacivanje programa na drugi računar

Pokrenut program ne može da se preseli: njegova memorija, otvoreni fajlovi i veza sa grafičkom kartom ostaju na računaru na kom je pokrenut. Sa dva monitora na jednom računaru program se i ne seli, samo se njegova slika crta na drugom mestu. Zato postoje dva puta. Drugi, živa slika prozora, napravljen je u verziji 1.7 (`mirror.go`).

### Predaja, bez slike

Prozor se gurne preko ivice, a drugi računar otvori isto: stranicu u pregledaču, dokument ili folder. Fajl se pre toga prenese postojećim putem.

- Trošak je zanemarljiv, a program posle radi punom brzinom drugog računara.
- Ne prenosi nesačuvane izmene, prijave na sajtove, igre ni programe koje drugi računar nema.
- Može u Go-u.

Predaja je i dalje bolja za stranice i dokumente, jer posle nema ni kašnjenja ni troška. Mogu da postoje zajedno: prevlačenje preslikava, a prečica predaje.

### Šta može da se doda preslikanom prozoru

- **Da se ne vidi na svom računaru.** Prozor mora da bude na nekom ekranu, pa treba još jedan, nevidljiv: HDMI utikač koji glumi monitor ili drajver za virtuelni monitor. Drajver kvari „jedan .exe, bez instalacije“. Arbiter bi morao da razlikuje pravi ekran od `VirtualScreen()`.
- **Zvuk** na računaru na kom se prozor gleda.
- **Rad u svom prozoru dok je gost na tvom računaru.** Sada je mesto gosta u arbiteru samo jedno.