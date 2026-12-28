# Upcoming Episodes: plugin pentru Silo

[English](README.md) | **Română**

Arată în Silo episoadele care nu s-au lansat încă. Pentru fiecare episod viitor din calendarul Silo, pluginul ține un fișier mic, care nu se poate reda, într-o bibliotecă separată, „Episoade viitoare”. Silo arată episodul, cu data lansării, în serialul pe care îl ai deja, în toate aplicațiile.

## Capturi de ecran

Făcute pe un server de test, cu seriale fictive și fără imagini.

Fără plugin, un sezon care are deja date de lansare, dar niciun fișier, nu apare:

![Pagina serialului fără plugin: doar sezonul 1](docs/screenshots/before.png)

Cu pluginul apar sezonul și datele de lansare:

![Pagina serialului cu pluginul: sezonul 2 cu patru episoade viitoare și datele lor](docs/screenshots/after.png)

Setările pluginului:

![Pagina de setări a pluginului](docs/screenshots/settings.png)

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
- Creează substituenți pentru episoadele de azi până la 30 de zile în avans („Days ahead”, cel mult 180). Pentru sezoane anunțate mai devreme, mărește valoarea.
- Șterge un substituent când apare fișierul real, când episodul dispare din calendar sau la 7 zile după lansare (configurabil). Îl reface dacă data se schimbă.
- Scrie doar în folderul lui și șterge doar fișiere pe care le-a creat și care nu s-au schimbat; le ține minte în `.silo-upcoming-episodes.json`.
- Nu modifică bibliotecile tale. Excepție: scoate din ele folderul adăugat de versiunea 0.2.
- Dacă dezactivezi biblioteca „Episoade viitoare”, pluginul nu mai schimbă nimic.
- Dacă Silo nu răspunde, se oprește fără să șteargă nimic. Un calendar complet gol nu duce la ștergeri, în afara celor expirate.

## De ce o bibliotecă separată și un fișier care nu se redă

- Silo ține data adăugării și anunțul de episod nou pentru fiecare bibliotecă în parte. Într-o bibliotecă separată, substituentul nu le consumă pe ale episodului real.
- Substituentul este un text cu nume de video. Silo listează episodul, îl marchează ca imposibil de citit și refuză redarea, deci nu poate ajunge vizionat prin redare.

## Limite cunoscute

- Clientul web Silo scrie „Damaged file” sub un episod viitor. Eticheta vine din Silo și dispare când sosește episodul real.
- Dacă ești la zi cu un serial, substituentul apare la „Următorul episod”. Nu ascunde cardul: Silo ar scoate tot serialul din rând.
- Dacă ești la zi cu un serial, notificarea de episod nou poate veni la crearea substituentului, nu la sosirea episodului real.
- Substituenții apar la „adăugate recent” pe ecranul principal.
- Un cont limitat la anumite biblioteci nu vede substituenții până nu primește acces la „Episoade viitoare”. Un cont fără limită îi vede pe toți.
- Biblioteca „Episoade viitoare” apare în aplicații lângă celelalte.
- Serialele fără ID TVDB, TMDB sau IMDb sunt sărite.
- Episoadele speciale (sezonul 0) nu sunt în calendarul Silo.
- Serialele cu altă ordine a episoadelor decât cea implicită nu au fost testate.
- Versiunea ARM64 a fost compilată, dar nu și rulată.

## Dezvoltare

```bash
make test
```

```bash
make build
```

Pentru un release, mărește versiunea din `manifest.json`, urcă pe `main`, apoi pornește workflow-ul „Release” din fila Actions.

## Licență

Copyright (C) 2026 nomaxro. Licențiat sub GNU Affero General Public License, doar versiunea 3 (`AGPL-3.0-only`). Vezi [LICENSE](LICENSE).
