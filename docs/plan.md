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

### B. Prenos slike jednog prozora

Program ostaje na A, a B prikazuje njegovu sliku u prozoru bez okvira i vraća klikove i kucanje.

Sirova slika 1920×1080 na 60 slika u sekundi je oko 4 Gbit/s, pa mora da se komprimuje. Brojevi ispod su procena, nisu izmereni na ovim računarima:

| | Procena za 1080p, 60 slika u sekundi |
|---|---|
| Mreža | 10–25 Mbit/s dok se slika menja, skoro ništa dok miruje |
| Procesor | nekoliko procenata ako grafička karta komprimuje H.264, a celo jezgro ili više bez toga |
| Kašnjenje | oko 30–60 ms na žičnoj mreži, više i neravnomernije na Wi-Fi |

- Hvatanje: `Windows.Graphics.Capture` hvata jedan prozor i kad je prekriven, ali ne i kad je minimizovan. Šalje sliku samo kad se nešto promeni.
- Kompresija i prikaz: Media Foundation sa grafičkom kartom, pa Direct3D.
- Unos može kroz postojeći arbiter, jer je klik u preslikani prozor isto što i unos gosta na A. Prozor zato na A mora da ostane na mestu gde ga drugi ne prekriva.
- Zvuk ostaje na A. Zaštićen video (Netflix) biće crn.
- Ovde Rust ima smisla, kao zaseban pomoćni program: sve je WinRT i Direct3D, za šta `windows-rs` ima gotove omotače.

Pravo „proširenje desktopa“, gde prozor samo odvučeš preko ivice, traži i drajver za virtuelni monitor. Takav drajver mora da bude potpisan, a cela slika tog monitora se opet prenosi.

### Preporuka

Prvo predaja (A), jer koristi postojeći prenos fajlova i rešava dokumente i stranice bez troška. Prenos slike (B) vredi probati tek ako predaja nije dovoljna, i to prvo kao merenje na jednom prozoru. Korisnik je ranije odlučio da nema prenosa slike, pa B ne počinji bez njegovog izričitog pristanka.
