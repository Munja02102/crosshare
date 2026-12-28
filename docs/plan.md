# Plan: prevlačenje fajlova i prebacivanje programa

Ništa odavde još nije napravljeno. Kad se deo završi, obriši ga odavde i opiši u README.md i CLAUDE.md.

## 1. Prevlačenje fajlova preko ivice

**Cilj:** korisnik u Exploreru uhvati fajl, drži levo dugme, gurne miš preko ivice i pusti ga u folder ili program na drugom računaru.

**Jezik:** Go. Prevlačenje je Windows OLE (COM). COM objekat je tabela pokazivača na funkcije, a to može da se napravi preko `syscall.NewCallback`, koji program već koristi za hook i prozore. Rust ima gotove omotače (`windows-rs`), ali bi pozivao iste Windows funkcije i imao ista ograničenja, uz drugi jezik i drugi alat za izgradnju.

### Glavna prepreka: administrator

CrosShare radi kao administrator, a Explorer kao običan korisnik. Windows ne dozvoljava prevlačenje iz običnog programa u administratorski prozor. Zato prevlačenje radi **pomoćni proces** bez administratorskih prava: isti `.exe` sa argumentom `-drag`, pokrenut sa pravima Explorera (`CreateProcessWithTokenW`), koji sa glavnim razgovara preko cevi kao konzola (`-viewer`). Unos i dalje šalje glavni proces.

### Tok

Računar A je onaj sa kog se fajl vuče, B onaj na koji se spušta.

1. **Prepoznavanje (A).** Sada `arbiter.pushes` ne dozvoljava prelazak dok je dugme pritisnuto. Kad korisnik gura ivicu sa levim dugmetom, pomoćni proces na ivici pokaže mali, skoro nevidljiv prozor sa `IDropTarget`. Ako Windows javi `DragEnter` sa `CF_HDROP`, u toku je prevlačenje fajlova. Za pomeranje prozora ili označavanje teksta to se ne desi, pa se ponaša kao i do sada.
2. **Preuzimanje (A).** Glavni proces pošalje otpuštanje dugmeta nad tim prozorom. Explorer time normalno završi prevlačenje, a mi dobijemo putanje. Vraćamo `DROPEFFECT_COPY`, pa se original ne briše.
3. **Prelazak.** Korisnik prelazi na B, a dugme fizički i dalje drži. Fajlovi se ponude postojećim putem (`transfers.announce`), uz novu poruku da su prevučeni, a ne kopirani, tako da clipboard ostaje netaknut.
4. **Nastavak (B).** Gost dobija pravi kursor. Glavni proces pritisne levo dugme nad prozorčićem pomoćnog procesa, a on pozove `DoDragDrop`. Od tog trenutka to je pravo Windows prevlačenje, pa folderi i programi reaguju kao i inače.
5. **Spuštanje (B).** Kad korisnik pusti dugme, to stigne kao običan unos i Windows spusti fajlove.
6. **Odustajanje.** Esc, povratak preko ivice, Ctrl+Alt+Home i prekid veze završavaju prevlačenje bez spuštanja.

### Prenos sadržaja

- Mali fajlovi (do `prefetch_mb`) kreću čim se pređe ivica, u privremeni folder, i nude se kao `CF_HDROP`. To razumeju skoro svi programi.
- Za velike bi Explorer stajao dok sve ne stigne. Oni se nude kao `CFSTR_FILEDESCRIPTORW` i `CFSTR_FILECONTENTS` (`IStream`), pa ih Explorer sam čita sa mreže, pokazuje napredak i upisuje pravo na odredište. Programi koji traže samo `CF_HDROP` velike fajlove neće prihvatiti. Za njih ostaje Ctrl+C / Ctrl+V.

### Koraci

| Korak | Šta se pravi | Gotovo kad |
|---|---|---|
| 0. Proba | `tools/dragprobe`: pomoćni proces bez administratorskih prava, prozorčić koji prima fajlove iz Explorera i `DoDragDrop` sa veštački pritisnutim dugmetom | Fajl iz Explorera uđe i izađe dok glavni proces radi kao administrator |
| 1. Slanje | Prepoznavanje na ivici i preuzimanje putanja | Fajl prevučen preko ivice stigne na drugi računar |
| 2. Spuštanje | `DoDragDrop` na drugom računaru, mali fajlovi | Fajl se spusti u folder i u Chrome |
| 3. Odustajanje | Esc, povratak, prekid veze | Nijedno dugme ne ostane pritisnuto |
| 4. Veliki fajlovi | `IStream` sa mreže | Fajl od nekoliko GB ide uz Explorerov prozor za napredak |

Korak 0 odlučuje o svemu. Ako veštački pritisnuto dugme ne pokrene `DoDragDrop` pouzdano, rezervno rešenje je **polica**: fajlovi pušteni na ivicu A pojave se na ivici B u malom prozoru, odakle ih korisnik uhvati novim klikom.

**Ograničenja.** Dok jedan vuče, drugi čeka sa klikovima (već prihvaćeno). U programe pokrenute kao administrator fajl neće moći da se spusti. Nova poruka traži novu verziju na oba računara.

## 2. Prebacivanje programa na drugi računar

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

Prvo prevlačenje fajlova, pa predaja (A), jer koristi isti prenos i rešava dokumente i stranice bez troška. Prenos slike (B) vredi probati tek ako predaja nije dovoljna, i to prvo kao merenje na jednom prozoru. Korisnik je ranije odlučio da nema prenosa slike, pa B ne počinji bez njegovog izričitog pristanka.
