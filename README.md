# cronaz

Narzędzie do budowania instalatorów aplikacji desktopowych na Windows —
na wyjściu jeden `.exe`, który instaluje program, tworzy skróty, wpis
w „Dodaj lub usuń programy" i deinstalator.

CLI jest napisane w Go. Sam instalator buduje jeden z dwóch silników:

- **NSIS** (domyślny) — klasyczny silnik NSIS 3.x, dołączony w `tools/nsis`
- **CRNZ1** — własny silnik napisany w Odin: samorozpakowujący się stub
  + kontener `.crnz` z kompresją LZMA. Format: `docs/crnz1-format.md`,
  status prac: `engine/STATUS.md`

## Możliwości

- **Własny UI kreatora** — strony w HTML/CSS/JS renderowane przez
  WebView2: powitanie, licencja (z wymaganym przewinięciem), opcje,
  wymagania sprzętowe, postęp z procentami, zakończenie
- **Trzy tryby UI** — `full` (kreator WebView2), `quick` (cichy
  instalator z paskiem postępu), `wizard` (klasyczny nsDialogs, tylko NSIS);
  `/S` zawsze instaluje cicho
- **Wymagania sprzętowe** — wersja Windows, architektura, RAM, wolne
  miejsce na dysku; tryb `warn` (ostrzeżenie na własnej stronie) lub
  `block`
- **Instalacja** — wybrany katalog, skróty na pulpicie i w menu Start,
  wpis ARP, deinstalator; przed instalacją sprawdza i zamyka
  uruchomioną aplikację
- **Weryfikacja** — każdy plik payloadu sprawdzany po ekstrakcji
  (braki = błąd, nie cichy fałsz)
- **Branding** — logo, ikona `.ico`, nazwa/wydawca/wersja/opis
  z configu

## Instalacja

Wklej to w PowerShell — skrypt pobierze najnowsze wydanie, zainstaluje
cronaz i doda go do PATH (od razu w tym samym oknie):

```powershell
irm https://kaitowicz.github.io/cronaz/install.ps1 | iex
```

Po zakończeniu możesz od razu budować instalator:

```powershell
cronaz build -c path/to/cronaz.json
```

## Użycie

```powershell
cronaz build -c cronaz.json                  # domyślnie silnik nsis
cronaz build -c cronaz.json --engine crnz1   # własny silnik CRNZ1
cronaz build -c cronaz.json --engine crnz1 --level 9
cronaz install                               # kopiuje cronaz + silniki do %LOCALAPPDATA%\Programs\cronaz
cronaz uninstall
cronaz version
```

Flagi crnz1: `--engine-dir` (ścieżka do `engine/`, auto-detekcja),
`--odin` (kompilator Odin — potrzebny tylko gdy binarki engine trzeba
zbudować od nowa), `--ui-host` (własny `cronaz-ui.exe`).

## Przykładowy `cronaz.json`

```json
{
  "app": {
    "id": "com.example.myapp",
    "name": "My App",
    "version": "1.0.0",
    "publisher": "Example",
    "tagline": "Krótki opis aplikacji."
  },
  "branding": { "logo": "logo.svg", "icon": "icon.ico" },
  "ui": { "mode": "full" },
  "pages": {
    "dir": "installer/pages",
    "order": ["welcome", "license", "options", "progress", "finish"],
    "license": { "file": "installer/assets/license.txt", "mustScroll": true },
    "finish": { "runApp": true }
  },
  "requirements": {
    "pages": "installer/pages/requirements.html.cronaz",
    "mode": "warn",
    "minWindows": "10",
    "arch": ["x64"],
    "minRamMb": 2048,
    "minDiskMb": 1024
  },
  "payload": {
    "from": "dist/win-unpacked",
    "executable": "My App.exe"
  },
  "install": {
    "defaultDir": "${LOCALAPPDATA}\\Programs\\${appName}",
    "mode": "per-user",
    "desktopShortcut": true,
    "startMenuShortcut": true
  },
  "build_dist": {
    "dir": "./dist-installer",
    "filename": "my-app-Setup-${version}.exe"
  }
}
```

Strony kreatora to pliki `*.html.cronaz` w katalogu `pages.dir` —
zwykły HTML z atrybutami `data-cronaz-action` / `data-cronaz-bind`
i obiektem `window.cronaz` do komunikacji ze silnikiem.

## Silnik CRNZ1

- Format kontenera: `docs/crnz1-format.md`
- Kod: `engine/crnz1` (format + LZMA), `engine/pack` (packer),
  `engine/stub` (instalator/deinstalator), `engine/unpack`
- Wydania zawierają gotowe binarki (`crnz-pack.exe`, `crnz-stub.exe`)
  — kompilator Odin potrzebny jest tylko przy zmianach w `engine/`.
- Aktualny status i znane ograniczenia: `engine/STATUS.md`

## Licencje

Kod cronaza jest na licencji MIT, opisanej w pliku [LICENSE](LICENSE).

Wydania (release) zawierają w `tools/nsis` pakiet NSIS 3.x, którym
cronaz buduje instalatory. NSIS jest na licencji zlib/libpng, a jego
moduł LZMA na Common Public License 1.0 z wyjątkiem dla LZMA.
Warunki tych licencji są w `tools/nsis/COPYING` w archiwum wydania.
Szczegóły: https://nsis.sourceforge.io/License
