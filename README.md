# Upcoming Episodes: plugin pentru Silo

Arată în Silo episoadele care nu s-au lansat încă. Pentru fiecare episod viitor din calendarul Silo, pluginul ține un video cu textul „Se lansează pe 12 ianuarie 2027”, într-o bibliotecă separată, „Episoade viitoare”. Silo îl arată în serialul pe care îl ai deja, în toate aplicațiile.

## Instalare

1. **Creează o cheie API** în Silo, dintr-un cont de administrator, fără restricții (scopes). Cheia are acces complet la server: nu o folosi în altă parte și revoc-o dacă dezinstalezi pluginul.
2. **Încarcă pluginul** din administrarea Silo, la pluginuri: `plugin-linux-amd64`, sau `plugin-linux-arm64` pentru servere ARM.
3. **Lipește cheia** în setările pluginului și salvează.

Restul face pluginul, în cel mult o oră sau imediat ce rulezi „Sync upcoming episodes” din lista de sarcini:

- își creează folderul lângă pluginurile Silo (în containerul standard: `/config/silo/upcoming-episodes`);
- creează substituenții pentru toate bibliotecile de seriale active;
- creează biblioteca „Episoade viitoare”, cu limba și sursele de metadate ale primei tale biblioteci de seriale.

La trecerea de la 0.2, mută singur substituenții din bibliotecile tale.

Nu trebuie modificat nimic în Docker, Proxmox sau LXC. Adresa `http://127.0.0.1:8080` e completată deja; schimb-o doar dacă Silo ascultă pe alt port în interiorul containerului.

Ca să vezi întâi ce ar face, pornește „Dry run”, rulează sarcina și citește jurnalul serverului:

```bash
docker logs --since 1h silo-server 2>&1 | grep upcoming-episodes
```

## Dezinstalare

Pornește „Remove everything” și rulează sarcina o dată. Pluginul șterge substituenții și biblioteca „Episoade viitoare”. Așteaptă un minut, verifică dacă episoadele viitoare au dispărut, apoi dezinstalează-l.

## Reguli

- Rulează la fiecare oră. Prima rulare poate dura câteva minute: lucrul continuă în fundal chiar dacă Silo arată sarcina ca terminată, iar jurnalul spune când s-a încheiat.
- Creează substituenți pentru episoadele de azi până la 30 de zile în avans (configurabil).
- Șterge un substituent când apare fișierul real, când episodul dispare din calendar sau la 7 zile după lansare (configurabil). Îl reface dacă data se schimbă.
- Scrie doar în folderul lui și șterge doar fișiere pe care le-a creat și care nu s-au schimbat; le ține minte în `.silo-upcoming-episodes.json`.
- Nu modifică bibliotecile tale. Excepție: scoate din ele folderul adăugat de versiunea 0.2.
- Dacă dezactivezi biblioteca „Episoade viitoare”, pluginul nu mai schimbă nimic.
- Dacă Silo nu răspunde, se oprește fără să șteargă nimic. Un calendar complet gol nu duce la ștergeri, în afara celor expirate.

## De ce o bibliotecă separată și un video de o oră

- Silo ține data adăugării și anunțul de episod nou pentru fiecare bibliotecă în parte. Într-o bibliotecă separată, substituentul nu le consumă pe ale episodului real.
- Silo ignoră primele câteva procente dintr-un video și îl marchează ca vizionat aproape de final. Cu o oră de imagine fixă, un substituent pornit din greșeală nu ajunge vizionat. Un fișier are circa 7 MB.

## Limite cunoscute

- Dacă ești la zi cu un serial, substituentul apare la „Următorul episod”. Nu ascunde cardul: Silo ar scoate tot serialul din rând.
- Dacă ești la zi cu un serial, notificarea de episod nou poate veni la crearea substituentului, nu la sosirea episodului real.
- Substituenții apar la „adăugate recent” pe ecranul principal.
- Un cont limitat la anumite biblioteci nu vede substituenții până nu primește acces la „Episoade viitoare”. Un cont fără limită îi vede pe toți.
- Biblioteca „Episoade viitoare” apare în aplicații lângă celelalte.
- Serialele fără ID TVDB, TMDB sau IMDb sunt sărite.
- Episoadele speciale (sezonul 0) nu sunt în calendarul Silo.
- Serialele cu altă ordine a episoadelor decât cea implicită nu au fost testate.

## Dezvoltare

```bash
make test
```

```bash
make build
```
