# cronaz

Instalator aplikacji desktopowych na Windows, pisany w Go.

Docelowo robi to samo co [Paindabear/painda-wizard](https://github.com/Paindabear/painda-wizard), tylko bez Electrona i bez NSIS: bierze gotowy folder aplikacji, pokazuje kreator z brandingiem i daje jeden `.exe`, który instaluje program.

## Co chcemy

- kreator: powitanie, licencja, prywatność, opcje, postęp, koniec
- branding: logo, ikona instalatora (wygląd stron HTTP/HTML — po stronie autora)
- instalacja do wybranego folderu, skróty w menu Start i na pulpicie
- wpis w Panelu sterowania i deinstalator
- sprawdzanie, czy aplikacja już działa
- tryb cichy `/S` i `/D=ŚCIEŻKA`
- podpisywanie kodu

## Status

Szkielet. Kod będzie pisany etapami.
