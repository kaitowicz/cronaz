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

## Instalacja

Wklej to w PowerShell — skrypt pobierze najnowsze wydanie, zainstaluje cronaz i doda go do PATH (od razu w tym samym oknie):

```powershell
irm https://kaitowicz.github.io/cronaz/install.ps1 | iex
```

Po zakończeniu możesz od razu budować instalator:

```powershell
cronaz build -c path/to/cronaz.json
```

## Status

Szkielet. Kod będzie pisany etapami.

## Licencje

Kod cronaza jest na licencji MIT, opisanej w pliku [LICENSE](LICENSE).

Wydania (release) zawierają w `tools/nsis` pakiet NSIS 3.x, którym cronaz buduje instalatory. NSIS jest na licencji zlib/libpng, a jego moduł LZMA na Common Public License 1.0 z wyjątkiem dla LZMA. Warunki tych licencji są w `tools/nsis/COPYING` w archiwum wydania. Szczegóły: https://nsis.sourceforge.io/License
