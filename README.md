# Upcoming Episodes: plugin pentru Silo

Arată în Silo episoadele care nu s-au lansat încă. Pentru fiecare episod viitor din calendarul Silo, pluginul ține un video de cinci secunde cu textul „Se lansează pe 12 ianuarie 2027”. Silo îl listează ca pe orice episod, deci apare în toate aplicațiile.

## Instalare

1. **Creează o cheie API** în Silo, dintr-un cont de administrator, fără restricții (scopes). Cheia are acces complet la server: nu o folosi în altă parte și revoc-o dacă dezinstalezi pluginul.
2. **Încarcă pluginul** din administrarea Silo, la pluginuri: `plugin-linux-amd64`, sau `plugin-linux-arm64` pentru servere ARM.
3. **Lipește cheia** în setările pluginului și salvează.

Restul face pluginul, în cel mult o oră sau imediat ce rulezi „Sync upcoming episodes” din lista de sarcini:

- își creează folderul lângă pluginurile Silo (în containerul standard: `/config/silo/upcoming-episodes`);
- îl adaugă la fiecare bibliotecă de seriale activă, câte un subfolder pentru fiecare;
- creează substituenții și pornește scanarea.

Nu trebuie modificat nimic în Docker, Proxmox sau LXC. Adresa `http://127.0.0.1:8080` e completată deja; schimb-o doar dacă Silo ascultă pe alt port în interiorul containerului.

Ca să vezi întâi ce ar face, pornește „Dry run”, rulează sarcina și citește jurnalul serverului:

```bash
docker logs --since 1h silo-server 2>&1 | grep upcoming-episodes
```

## Dezinstalare

Pornește „Remove everything” și rulează sarcina o dată. Pluginul șterge substituenții și își scoate folderul din biblioteci. Așteaptă un minut, verifică dacă episoadele viitoare au dispărut, apoi dezinstalează-l.

## Reguli

- Rulează la fiecare oră. Prima rulare poate dura câteva minute: lucrul continuă în fundal chiar dacă Silo arată sarcina ca terminată, iar jurnalul spune când s-a încheiat.
- Creează substituenți pentru episoadele de azi până la 30 de zile în avans (configurabil).
- Șterge un substituent când apare fișierul real, când episodul dispare din calendar sau la 7 zile după lansare (configurabil). Îl reface dacă data se schimbă.
- Scrie doar în folderul lui și șterge doar fișiere pe care le-a creat și care nu s-au schimbat; le ține minte în `.silo-upcoming-episodes.json`.
- Dintre setările bibliotecilor, schimbă doar lista de căi, și doar ca să-și adauge sau să-și scoată folderul.
- Dacă Silo nu răspunde, se oprește fără să șteargă nimic. Un calendar complet gol nu duce la ștergeri, în afara celor expirate.

## Limite cunoscute

- Pentru Silo, substituentul este un episod disponibil: poate apărea la „Următorul episod” și la cele adăugate recent, poate fi marcat ca vizionat și nu mai figurează ca lipsă.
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
