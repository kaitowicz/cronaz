# cronaz

Instalator aplikacji desktopowych na Windows, pisany w Go.

Docelowo robi to samo co [Paindabear/painda-wizard](https://github.com/Paindabear/painda-wizard), tylko bez Electrona i bez NSIS: bierze gotowy folder aplikacji, pokazuje kreator z brandingiem i daje jeden `.exe`, który instaluje program.

## Co chcemy

- kreator: powitanie, licencja, prywatność, opcje, postęp, koniec
- branding: logo, ikona instalatora (wygląd stron HTTP/HTML — po stronie autora)
- instalacja do wybranego folderu, skróty w menu Start i na pulpicie
- wpis w Panelu sterowania i deinstalator
- sprawdzanie, czy aplikacja już działa
- sprawdzanie wymagań sprzętowych z configu (`requirements`: Windows, architektura, RAM, wolne miejsce na dysku) z ostrzeżeniem na własnej stronie HTML — opis w [docs/architektura.md](docs/architektura.md), sekcja 3b
- tryb cichy `/S` i `/D=ŚCIEŻKA`
- podpisywanie kodu

## Status

Szkielet. Kod będzie pisany etapami.
