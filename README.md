# CrosShare

CrosShare spaja dva Windows računara koji stoje jedan pored drugog, tako da dva korisnika mogu da rade zajedno. Svako može mišem da pređe preko ivice ekrana na drugi monitor i da tamo klikće, kuca i pastuje, **dok drugi korisnik radi na istom računaru**.

- **Dva korisnika istovremeno.** Svako ima svoj kursor i svoj prozor u kom kuca. Kursor gosta je u boji.
- **Zajednički clipboard.** Tekst, slike i fajlovi se kopiraju na jednom računaru, a pastuju na drugom.
- **Šifrovana veza.** Računari se povezuju direktno preko lokalne mreže, a poveže se samo onaj ko ima isti ključ.
- **Jedan `.exe`, bez instalacije.** Program ne prenosi sliku ekrana, jer su monitori jedan pored drugog.

## Pokretanje

1. Kopiraj isti `crosshare.exe` na oba računara. Na prvom ga pokreni kao administrator da napravi `config.json`, pa ga zatvori.
2. Kopiraj taj `config.json` na drugi računar. `key` mora biti isti na oba.
3. Na **svakom** računaru u `"peer"` upiši IP adresu **drugog** računara.
4. `"peer_side"` kaže gde je drugi monitor: na jednom računaru `"right"`, na drugom `"left"`.
5. Pokreni program kao administrator na oba. Ikona pored sata je siva dok čeka, a u boji kad se računari povežu.

Oba računara i čekaju vezu i zovu drugi, na istom portu. Dovoljno je da veza prođe u jednom smeru.

### Prelazak sa CrossShare na CrosShare

Program se ranije zvao CrossShare (`crossshare.exe`). Postojeći `config.json` važi i dalje, a stara i nova verzija mogu međusobno da se povežu. Windows dozvolu za mrežu pamti po imenu fajla, pa će za `crosshare.exe` možda ponovo pitati.

### Ako se ne poveže

Dok program radi na oba računara, proveri sa svakog (upiši IP drugog):

```powershell
Test-NetConnection IP_DRUGOG_RACUNARA -Port 23000
```

`TcpTestSucceeded : True` bar sa jednog računara znači da je mreža u redu. Ako je na oba `False`, dozvoli port u PowerShell-u kao administrator:

```powershell
New-NetFirewallRule -DisplayName "CrosShare port" -Direction Inbound -Action Allow -Protocol TCP -LocalPort 23000 -RemoteAddress LocalSubnet
```

## Korišćenje

- Program radi u pozadini, sa ikonom pored sata (možda je pod strelicom `^`). Klik otvara konzolu sa porukama, a desni klik ima **Zaustavi**.
- U konzoli **Ctrl+C** zaustavlja program. Zatvaranje konzole na X ga ne zaustavlja.
- Gurni miš preko ivice da pređeš, i nazad da se vratiš. Računa se samo pomeraj kad je miš već na ivici (`edge_push_px`).
- **Ctrl+Alt+Home** vraća svakoga na svoj računar.
- Kopirani tekst, slike i fajlovi rade u oba smera sa Ctrl+C / Ctrl+V. Clipboard je zajednički: važi ono što je poslednje kopirano, bilo ko da je kopirao.
- Fajlovi preko 100 MB: prvi Ctrl+V pokreće preuzimanje, a posle zvučnog signala Ctrl+V ih pastuje.

## config.json

Fajl stoji pored `crosshare.exe`. Izmene važe tek kad se program ponovo pokrene.

| Polje | Značenje |
|---|---|
| `peer` | IP drugog računara. Prazno znači da ovaj računar samo čeka vezu. |
| `port` | Isti na oba, podrazumevano 23000. |
| `peer_side` | Gde je drugi monitor: na jednom računaru `"right"`, na drugom `"left"`. |
| `key` | Tajni ključ, isti na oba. Ko ga ima može da upravlja računarom, pa ga ne deli. |
| `cursor_color` | Boja kursora drugog korisnika na ovom ekranu. |
| `my_ghost_color` | Boja tvog kursora dok drugi korisnik koristi pravi. |
| `edge_push_px` | Koliko piksela treba gurnuti preko ivice da miš pređe. Podrazumevano 50, a 0 znači odmah. Svaki računar ima svoje podešavanje. |
| `prefetch_mb` | Do ove veličine se kopirani fajlovi šalju odmah. |

## Ograničenja

- Dok jedan korisnik drži dugme miša, klikovi i kucanje drugog čekaju da ga pusti. Klikovi koji čekaju duže od 1,5 s se odbacuju, kucanje ne.
- Prozori treba da budu jedan pored drugog. Ako se preklapaju ili su preko celog ekrana, smenjivaće se napred-nazad dok oba kucaju.
- Otvoreni meniji mogu da se zatvore kad drugi korisnik klikne ili kuca.
- Oba korisnika u istom prozoru dele kursor za tekst.
- UAC ekran, Ctrl+Alt+Del i zaključan ekran ne rade preko mreže. Igre često neće raditi istovremeno.

## Kako radi

Windows ima samo jedan pravi kursor i jedan prozor u fokusu. CrosShare hvata miš i tastaturu oba korisnika i pozajmljuje fokus i kursor onome kome trebaju. Unos drugog za to vreme čeka u redu, obično samo trenutak.

Program je napisan u Go-u i nema spoljnih zavisnosti. Izgradnja:

```powershell
go build -trimpath -ldflags "-s -w -H windowsgui" -o crosshare.exe .
```

Struktura koda, testovi i pravila za rad na projektu su u [CLAUDE.md](CLAUDE.md).
