# Upcoming Episodes: plugin pentru Silo

Arată în Silo episoadele care nu s-au lansat încă. Pentru fiecare episod viitor din calendarul Silo, pluginul ține un video de cinci secunde cu textul „Se lansează pe 12 ianuarie 2027”. Silo îl listează ca pe orice episod, deci apare în toate aplicațiile.

## Instalare

1. **Creează un folder nou și gol**, în care Silo poate scrie, în afara folderelor media. În Docker, adaugă-l la `volumes`, lângă media:

   ```yaml
   - /opt/silo/upcoming:/mnt/upcoming
   ```

   Folderul trebuie să aparțină utilizatorului din `PUID`/`PGID` (implicit `1000:1000`). Repornește containerul.
2. **Adaugă `/mnt/upcoming` ca a doua cale** la biblioteca de seriale din Silo.
3. **Creează o cheie API** în Silo, dintr-un cont de administrator, fără restricții (scopes). Silo cere drepturi de administrator pentru a porni o scanare. Cheia are acces complet la server: nu o folosi în altă parte și revoc-o dacă dezinstalezi pluginul.
4. **Încarcă pluginul** (`plugin-linux-amd64` sau `plugin-linux-arm64`) din administrarea Silo, la pluginuri.
5. **Completează setările**: adresa (`http://127.0.0.1:8080` în containerul standard), cheia și folderul. Verificarea conexiunii spune ce lipsește.
6. **Rulează o dată cu „Dry run” pornit.** Nu se scrie nimic; jurnalul serverului arată ce s-ar crea:

   ```bash
   docker compose logs silo | grep upcoming-episodes
   ```

   Dacă lista e bună, oprește „Dry run”. Pluginul rulează apoi la fiecare 6 ore.

Ține folderul în afara căilor cunoscute de Sonarr, altfel Sonarr ar putea lua substituenții drept episoade.

## Reguli

- Creează substituenți pentru episoadele de azi până la 30 de zile în avans (configurabil).
- Șterge un substituent când apare fișierul real, când episodul dispare din calendar sau la 7 zile după lansare (configurabil). Îl reface dacă data se schimbă.
- Scrie doar în folderul lui și șterge doar fișiere pe care le-a creat și care nu s-au schimbat; le ține minte în `.silo-upcoming-episodes.json`.
- Dacă Silo nu răspunde, se oprește fără să șteargă nimic. Un calendar complet gol nu duce la ștergeri, în afara celor expirate.

## Limite cunoscute

- Pentru Silo, substituentul este un episod disponibil: poate apărea la „Următorul episod” și la cele adăugate recent, poate fi marcat ca vizionat și nu mai figurează ca lipsă.
- Serialele fără ID TVDB, TMDB sau IMDb sunt sărite.
- Episoadele speciale (sezonul 0) nu sunt în calendarul Silo.
- Serialele cu altă ordine a episoadelor decât cea implicită nu au fost testate.
- Înainte de dezinstalare, șterge conținutul folderului și scanează biblioteca, altfel substituenții rămân.

## Dezvoltare

```bash
make test
```

```bash
make build
```
