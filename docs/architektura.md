# Architektura `cronaz` (na bazie NSIS)

Ten dokument opisuje, jak `cronaz` odtworzy funkcje `painda-wizard` na silniku **NSIS 3.11**, zamiast pakować do każdego instalatora całego Electrona.

> **Uwaga o źródłach referencyjnych:** W `C:\Users\Prezes\Desktop\cronaz` nie było plików `painda-wizard`, więc analiza powstała na podstawie forka `kaitowicz/painda-wizard` (który ma `packages/wizard`, `packages/runtime/electron/installer` oraz `examples/hello` zamiast `examples/demo-app`). Źródła NSIS analizowano z lokalnego klonu `third_party/nsis`.

---

## 1. Co robi `painda-wizard` (podsumowanie analizy)

W `painda-wizard` całość dzielą dwa pakiety:

1. **`packages/wizard` (CLI + schema konfiguracji)**
   - `src/config.ts` — walidacja Zod (`app`, `branding`, `pages`, `payload`, `output`, `signing`, `hooks`).
   - `src/loadConfig.ts` — ładowanie `painda.config.{ts,mts,js,mjs,json}` (przez `jiti` dla TS).
   - `src/cli.ts` — komendy `init`, `check`, `build`.
   - `src/build.ts` — walidacja wejść, staging `payload/`, `assets/` (`logo`, `background`, `license`, `privacy`) i `hooks/` (`preInstall.ps1`, `postInstall.ps1`), zapis `painda.runtime-config.json`, odpalenie `electron-builder` (target `portable`, `requestedExecutionLevel` zależny od `installMode`), opcjonalne podpisywanie certyfikatem `.pfx` z timestampem RFC 3161 (`signtoolOptions`).

2. **`packages/runtime` (instalator w Electronie + React)**
   - `src/App.tsx` — przepływ kreatora: `welcome` → (`license`) → (`privacy`) → (`options`) → `progress` → `finish`, plus ekrany pomocnicze: `app-running`, `maintenance` (naprawa/reinstalacja/odinstalowanie), `update` (`--painda-update`).
   - `src/pages/License.tsx` — wymuszenie przewinięcia do końca (`mustScroll`) przed odblokowaniem checkboxa.
   - `electron/main.ts` —
     - tryb cichy kompatybilny z NSIS: `/S`, `/s`, `-s`, `--silent` oraz `/D=ŚCIEŻKA` / `--install-path=ŚCIEŻKA` (w trybie cichym JSON-Lines na stdout, automatyczne zamykanie działającej aplikacji),
     - blokada pojedynczej instancji (`EXIT_ALREADY_RUNNING = 1618`) i kody wyjścia MSI (`0`, `1602`, `1603`, `1618`, `3010`),
     - weryfikacja SHA-256 sidecara `.sha256` przed uruchomieniem `uninstall.ps1`.
   - `electron/installer/run.ts` — pipeline instalacji z wagami postępu (`extract` 62%, `shortcuts` 10%, `registry` 10%, `finalize` 16%) oraz stosem **LIFO rollback** przy błędzie lub anulowaniu.
   - `electron/installer/extract.ts` — kopiowanie rekurencyjne z retry (`EBUSY`/`EPERM`/`EACCES`/`ETXTBSY`, opóźnienia 100/500/2000 ms).
   - `electron/installer/running-app.ts` — `tasklist /FI "IMAGENAME eq ..." /FO CSV /NH` + grzeczne `taskkill /IM` (WM_CLOSE, czekanie do 5 s) → eskalacja `taskkill /F /IM ... /T`.
   - `electron/installer/shortcuts.ts` — skróty `.lnk` przez PowerShell (`WScript.Shell`) na pulpicie i w Menu Start (opcjonalny podfolder wydawcy).
   - `electron/installer/registry.ts` — wpis w `HKCU` (`per-user`) lub `HKLM` (`per-machine`) pod `...\CurrentVersion\Uninstall\<appId>` (`DisplayName`, `DisplayVersion`, `Publisher`, `InstallLocation`, `UninstallString`, `QuietUninstallString`, `DisplayIcon`, `HelpLink`, `EstimatedSize`, `NoModify`, `NoRepair`) + opcjonalny autostart `...\CurrentVersion\Run`.
   - `electron/installer/uninstall-script.ts` — generowanie `uninstall.ps1` + `.sha256` i usuwanie katalogu przez opóźniony `cmd /c timeout /t 2 & rd /s /q`.
   - `electron/installer/hooks.ts` — opcjonalne `preInstall.ps1` (fatalny przy błędzie → rollback) i `postInstall.ps1` (ostrzeżenie niefatalne) ze zmiennymi środowiskowymi `PAINDA_*`.
   - `electron/security.ts` — walidacja URL (`http`/`https`), walidacja ścieżki instalacji (bez `..` i znaków metaskładniowych, tylko pod dozwolonymi katalogami), `psSingleQuote`, `compareSemver`.

---

## 2. Jak NSIS działa od środka (na bazie `third_party/nsis`)

Kluczowe fakty z kodu źródłowego NSIS:

- **Format wynikowego `.exe`** (`Source/exehead/fileform.h`):
  - `exehead` (~34–40 KB; w NSIS 3.11 LZMA unicode stub ma 38 400 B),
  - `firstheader`,
  - skompresowane nagłówki (`pages`, `section`, `entries`/opcode'y, `strings`, `language tables`, `colors`),
  - skompresowany blok danych (`data block`: spakowany payload + dane deinstalatora),
  - opcjonalne CRC (4 B).
- **Wykonywanie w trybie cichym i `/D=`** (`Source/exehead/Main.c`):
  - `/S` ustawia `g_exec_flags.silent = 1` jeszcze przed załadowaniem nagłówków (skrypt nie może go wyłączyć).
  - `/D=ŚCIEŻKA` musi być ostatnim argumentem (bez cudzysłowów) — wpisuje ścieżkę bezpośrednio do `state_install_directory` i obcina ją z dalszej linii poleceń.
- **Deinstalator** (`Source/exehead/Main.c`):
  - Wygenerowany przez `WriteUninstaller "$INSTDIR\Uninstall.exe"`.
  - Przy uruchomieniu bez `_?=` kopiuje się do `$TEMP\~nsuX.tmp\Un.exe` i uruchamia potomny proces z `_?=$INSTDIR\`, dzięki czemu może usunąć własny folder instalacji bez haków z `timeout /t 2` w `cmd.exe`.
- **Strony niestandardowe i zdarzenia** (`Source/exehead/Ui.c`, `Contrib/nsDialogs/nsDialogs.c`):
  - `Page custom creatorFn leaveFn` daje pełną kontrolę nad oknem strony przez plugin `nsDialogs` (albo własny plugin DLL).
  - Standardowa strona licencji (`Contrib/Modern UI 2/Pages/License.nsh`) obsługuje `LicenseForceSelection checkbox`, ale **nie ma wbudowanego wymuszenia przewinięcia do końca (`mustScroll`)** — do tego trzeba użyć strony `nsDialogs` / własnej kontrolki RichEdit / WebView2 z nasłuchem przewinięcia.
- **System pluginów** (`Source/exehead/plugin.c`, `Contrib/ExDLL/pluginapi.h`):
  - Plugin to zwykła biblioteka DLL ładowana do procesu instalatora (`$PLUGINSDIR`).
  - Eksportuje funkcje `void __cdecl Fn(HWND hwndParent, int string_size, LPTSTR variables, stack_t **stacktop, extra_parameters *extra)`.
  - Komunikacja odbywa się przez stos NSIS (`pushstring`/`popstring`), zmienne (`$0`–`$9`, `$R0`–`$R9`, `$INSTDIR`) i wywołania zwrotne (`extra->ExecuteCodeSegment`).
  - `RegisterPluginCallback(hModule, proc)` pozwala utrzymać DLL w pamięci między stronami i posprzątać przy `NSPIM_UNLOAD`.
- **Architektura binariów**:
  - Oficjalna dystrybucja NSIS 3.11 (`tools/nsis/Stubs`, `tools/nsis/Plugins`) jest **32-bitowa (`x86-unicode` / `x86-ansi`)**. Każda własna DLL-ka pluginu musi być skompilowana pod **x86 (32-bit)** i **Unicode (UTF-16)**.

---

## 3. Jak `cronaz` zrobi własne strony i branding (porównanie opcji)

| Podejście | Wygląd i branding | Rozmiar narzutu | Toolchain | Ryzyka / minusy |
|---|---|---|---|---|
| **A. Czysty NSIS + MUI2 + `nsDialogs`** | Podstawowy Win32 (bitmapy nagłówka/tła, kolory `SetCtlColors`, fonty). Trudne zaokrąglenia, cienie, SVG, animacje. | ~50–150 KB | Tylko `makensis.exe` | Daleko od estetyki `painda-wizard`, brak natywnego SVG i nowoczesnego UI. |
| **B. NSIS + własny plugin C++ (Win32 / GDI+ / WebView2)** | **Pełna zgodność z `painda-wizard`**: HTML/CSS/SVG (w WebView2) albo natywny rysunek Direct2D/GDI+. Kolory, gradienty, logo SVG, tryb ciemny/jasny, scroll-to-accept z pikselową precyzją. | ~20–120 KB DLL (WebView2 korzysta z systemowego runtime Edge w Win 10/11) | MSVC Build Tools lub MinGW-w64 `i686` | Wymaga fallbacku na `nsDialogs`/MUI2 na starych maszynach bez WebView2; trzeba dopilnować DPI i komunikacji IPC z `exehead`. |
| **C. NSIS + plugin DLL pisany w Go (`c-shared`, `GOARCH=386`)** | To samo co B (i tak wywołuje Win32/WebView2 przez cgo). | +2–5 MB na DLL | `go` + `i686-w64-mingw32-gcc` (CGO) | Duży narzut, GC/runtime Go w małym procesie 32-bitowym `exehead`, kłopotliwe wyładowanie DLL (`FreeLibrary`). **Niepolecane.** |

### Rekomendowana architektura docelowa

1. **CLI builder w Go (`cmd/cronaz`, `internal/...`)**
   - Jeden lekki plik binarny (`cronaz.exe`), brak `node_modules` po stronie użytkownika.
   - Komendy: `cronaz build -c cronaz.json` (docelowo też `init`, `check`).
   - Go parsuje config, waliduje wejście, **renderuje strony HTML z `installer/pages`** (podstawia zmienne z configu, wstrzykuje `cronaz-bridge.js` i zasoby brandingu), generuje `ui/manifest.json` oraz skrypt `.nsi`, uruchamia `makensis.exe` i opcjonalnie `signtool.exe`.
2. **Silnik instalacji: NSIS 3.11 (`x86-unicode`)**
   - Natywna kompresja payloadu (**LZMA solid** — typowo mniejsze `.exe` niż Electron portable o kilkadziesiąt MB).
   - Natywne `/S` i `/D=ŚCIEŻKA`, natywne `WriteUninstaller`, `CreateShortcut`, `WriteRegStr`/`WriteRegDWORD`.
3. **Warstwa UI (kreator): strony HTML per ekran (`installer/pages`, rozszerzenie `.html.cronaz`)**
   - **Konwencja projektu:** w configu podaje się `pages.dir` (domyślnie `installer/pages`), gdzie każda strona kreatora to osobny plik HTML z **wymaganym rozszerzeniem `.html.cronaz`** (w środku zwykły HTML):
     - `welcome.html.cronaz` — powitanie (logo, nazwa, wersja, tagline, przycisk „Dalej”)
     - `license.html.cronaz` — licencja (opcjonalne `mustScroll` z zablokowaniem „Dalej/Akceptuję” do przewinięcia)
     - `privacy.html.cronaz` — polityka prywatności (przyciski „Dalej” / „Pomiń” zależnie od potrzeb)
     - `options.html.cronaz` — wybór folderu instalacji i checkboxów (pulpit, menu Start)
     - `progress.html.cronaz` — pasek postępu i aktualna faza instalacji
     - `finish.html.cronaz` — podsumowanie, uruchomienie aplikacji i zamknięcie
   - **Walidacja:** `cronaz build` wymaga rozszerzenia `.html.cronaz`. Jeśli w `pages.dir` znajdzie plik `.html` lub `.htm` (np. `welcome.html`), build kończy się błędem z podpowiedzią zmiany nazwy na `welcome.html.cronaz`.
   - **Etap bieżący (działające WebView2 bez kompilatora C++):** `cronaz build` waliduje i renderuje cały folder `installer/pages` (na wyjściu w `ui/pages/` zapisuje już gotowe pliki `*.html` dla silnika przeglądarkowego), podstawia zmienne, dołącza mostek `cronaz-bridge.js` oraz `assets/logo.*`, kompiluje lekki host **WebView2 w czystym Go** (`cmd/cronaz-ui`, zero CGO) i pakuje `ui/` + `cronaz-ui.exe` do wnętrza `.exe`. Przy uruchomieniu bez `/S` NSIS w `.onInit` uruchamia `cronaz-ui.exe`; host sprawdza obecność WebView2 Runtime przed utworzeniem okna i po jego utworzeniu przywraca poprzednie okno na pierwszy plan. Komunikacja i **prawdziwy pasek postępu** działają przez pliki `state.ini` / `cmd.ini` / `progress.ini` (UTF-16LE). NSIS najpierw rozpakowuje payload do katalogu tymczasowego, weryfikuje pliki, a przy zatwierdzaniu zapisuje kopie zastępowanych plików i przy błędzie przywraca je bez kasowania całego `$INSTDIR`; skróty i wpis rejestru powstają dopiero po zatwierdzeniu plików. Fallback `nsDialogs` uruchamia się, gdy na maszynie brakuje WebView2 Runtime.
   - **Etap opcjonalny (plugin C++ `cronazui.dll`):** jeśli w przyszłości pojawi się kompilator C++ `x86-unicode`, host `cronaz-ui.exe` można zastąpić natywną DLL-ką osadzoną bezpośrednio w `exehead`, bez zmiany plików `*.html.cronaz` ani kontraktu `cronaz-bridge.js`.
   - W trybie `/S` plugin UI w ogóle nie startuje — działa czysty, bezokienkowy NSIS.

---

## 3a. Kontrakt stron HTML (`installer/pages`)

### Zmienne podstawiane przez `cronaz build`

Wszystkie wartości są bezpiecznie escapowane pod HTML:

| Zmienna | Źródło w configu |
|---|---|
| `{{app.id}}`, `{{app.name}}`, `{{app.version}}` | `app.*` |
| `{{app.publisher}}`, `{{app.publisherUrl}}`, `{{app.tagline}}` | `app.*` |
| `{{branding.logo}}` | Względna ścieżka do skopiowanego logo (np. `../assets/logo.svg`) |
| `{{install.defaultDir}}`, `{{install.mode}}` | `install.*` |
| `{{license.text}}`, `{{license.mustScroll}}` | `pages.license.*` |
| `{{privacy.text}}` | `pages.privacy.*` |
| `{{page.id}}`, `{{page.index}}`, `{{page.total}}` | Pozycja bieżącej strony w `pages.order` |

Wygląd stron jest w pełni odpowiedzialnością autora — `cronaz build` **nie wstrzykuje żadnych styli ani kolorów** z configu. Strona `.html.cronaz` to kompletny dokument HTML/CSS; można w niej definiować własne zmienne `:root` (np. paleta `--cronaz-*` jak w `examples/demo`). `cronaz build` dokleja tylko `<script src="../cronaz-bridge.js" defer>` do `<head>` (jeśli strona go nie załadowała sama).

### Akcje instalatora (`data-cronaz-action` i `window.cronaz`)

HTML może wywoływać akcje deklaratywnie przez atrybut `data-cronaz-action="..."` albo programowo przez obiekt `window.cronaz`:

| Atrybut / metoda | Znaczenie |
|---|---|
| `next` / `window.cronaz.next()` | Przejście do następnej strony w `pages.order` |
| `back` / `window.cronaz.back()` | Powrót do poprzedniej strony |
| `skip` / `window.cronaz.skip()` | Pominięcie bieżącej strony |
| `install` / `window.cronaz.install()` | Przejście do `progress.html` i start instalacji w NSIS |
| `choose-dir` / `window.cronaz.chooseDir()` | Otwarcie dialogu wyboru folderu instalacji |
| `cancel` / `window.cronaz.cancel()` | Anulowanie i zamknięcie instalatora |
| `close` / `window.cronaz.close()` | Zakończenie i zamknięcie instalatora (np. `Zakończ` na `finish.html.cronaz`) |
| `launch` / `window.cronaz.launch()` | Uruchomienie zainstalowanej aplikacji (sterowane przez `pages.finish.runApp`) |
| `window.cronaz.setOption(key, value)` | Zapis opcji (np. `desktopShortcut`, `startMenuShortcut`, `installPath`) |
| `window.cronaz.onProgress(cb)` | Subskrypcja postępu `{ percent, phase, message }` na `progress.html` |
| `continue` / `window.cronaz.continueInstall()` | Wyjście ze strony wymagań do pierwszego kroku kreatora — działa tylko w trybie `warn` (w `block` jest ignorowane) |
| `window.cronaz.getRequirements()` | Lista wyników sprawdzenia wymagań: `[{ key, required, actual, ok }]` |
| `window.cronaz.onRequirements(cb)` | Subskrypcja wyników sprawdzenia wymagań (wywołuje `cb(list)` po ich odebraniu) |
| `window.cronaz.getRequirementsMode()` | Tryb wymagań: `warn` lub `block` |

---

## 3b. Wymagania systemowe (`requirements`)

Opcjonalna sekcja `requirements` w `cronaz.json`. Gdy jej nie ma, instalator nie sprawdza niczego. Sprawdzenie wykonuje NSIS (`.onInit`) **przed pierwszą stroną kreatora**, przy pomocy wbudowanego pluginu `System` (bez dodatkowych wtyczek):

```json
"requirements": {
  "pages": "installer/pages/requirements.html.cronaz",
  "mode": "warn",
  "minWindows": "10",
  "arch": ["x64"],
  "minRamMb": 4096,
  "minDiskMb": 500
}
```

| Pole | Typ | Znaczenie |
|---|---|---|
| `pages` | string | Ścieżka (względem folderu configu) do strony `*.html.cronaz` pokazywanej przy niespełnionych wymaganiach. Wymagane, gdy `ui.mode` to `full` (WebView2); w `quick`/`wizard` nie jest potrzebne. |
| `mode` | `"warn"` / `"block"` | `warn` (domyślne): ostrzega i daje przycisk „instaluj mimo to”. `block`: blokuje instalację — jedyne wyjście to anuluj/zamknij. |
| `minWindows` | string | Minimalna wersja Windows: `"7"`, `"8"`, `"8.1"`, `"10"` lub `"11"` (sprawdzane przez `ntdll!RtlGetVersion`: major.minor.build, Win10 = build 10240, Win11 = 22000). |
| `arch` | string[] | Dozwolone architektury: `x86`, `x64`, `arm64`, `arm`. Odczyt z `PROCESSOR_ARCHITEW6432` / `PROCESSOR_ARCHITECTURE`. |
| `minRamMb` | number | Minimalna pamięć RAM w MB (`GlobalMemoryStatusEx`, całkowita pamięć fizyczna). |
| `minDiskMb` | number | Minimalne wolne miejsce na dysku w MB **na dysku docelowej ścieżki instalacji** (`$INSTDIR`; `GetDiskFreeSpaceExW`). |

Wszystkie pola sprawdzeń są opcjonalne — pominięte pole nie jest sprawdzane. Wyniki trafiają do `requirements.ini` w `$PLUGINSDIR` (sekcja `[cronaz]`, klucze `mode`, `failed` oraz dla każdego sprawdzenia `<klucz>.required`, `<klucz>.actual`, `<klucz>.ok`) i dalej do mostka:

- **`ui.mode: full`**: przy spełnionych wymaganiach kreator startuje normalnie od `welcome`. Przy niespełnionych host WebView2 otwiera stronę z `requirements.pages` (id `requirements`, renderowaną tak samo jak strony z `pages.order`). Strona dostaje listę przez `window.cronaz.getRequirements()` / `onRequirements(cb)`; akcje `cancel`/`close` zamykają instalator, a `continue` (przycisk „instaluj mimo to”) przechodzi do `welcome` tylko w trybie `warn`. W trybie `block` akcja `continue` jest ignorowana przez mostek i hosta. Gdy WebView2 nie zadziała i włączy się fallback `nsDialogs`, instalator pokazuje zwykłe okno komunikatu.
- **`ui.mode: quick`**: bez okna kreatora — `warn` pokazuje zwykłe okno pytania (Tak = kontynuuj, Nie = przerwij), `block` pokazuje komunikat i kończy instalator.
- **`ui.mode: wizard`**: jak `quick` (brak WebView2/HTML) — zwykłe okno pytania lub komunikatu w `.onInit`.
- **`/S` (tryb cichy)**: sprawdzanie jest pomijane, tak jak całe UI.

W podglądzie HTML (zwykła przeglądarka, bez hosta) mostek generuje przykładową listę z `manifest.requirements` (wszystkie pozycje `ok: false`), żeby dało się obejrzeć stronę `requirements.html`.

W docelowym pluginie `cronazui.dll` mostek wysyła wiadomości przez `window.chrome.webview.postMessage({ type, payload })`, a plugin przekłada je na operacje NSIS (`$INSTDIR`, dialog folderu, uruchomienie sekcji instalacji, `ExecShell`). W przeglądarce (bez WebView2 hosta) `cronaz-bridge.js` automatycznie uruchamia lekki *preview shim*, który pozwala przejść cały przepływ stron, testować `mustScroll` oraz symulować postęp instalacji.

---

## 4. Mapowanie funkcji `painda-wizard` → `cronaz` (NSIS)

| Funkcja | `painda-wizard` (Electron) | `cronaz` (NSIS + Go CLI) |
|---|---|---|
| **Konfiguracja** | `painda.config.ts` (Zod + `jiti`) | `cronaz.json` (docelowo też opcjonalny YAML/TS wrapper), walidowany w Go |
| **Pakowanie payloadu** | `cpSync` do `resources/payload` + `electron-builder` (asar/portable) | `File /r` generowane przez CLI (z uwzględnieniem `exclude`) + `SetCompressor /SOLID lzma` |
| **Powitanie** | `Welcome.tsx` (logo, tytuł, podtytuł, tagline) | Strona `welcome` (Etap 1: MUI2/nsDialogs, Etap 2: `cronazui.dll` WebView2) |
| **Licencja + scroll** | `License.tsx` (`mustScroll` + checkbox) | Etap 1: `nsDialogs` + RichEdit/Edit z kontrolą `GetScrollInfo` / `EM_GETFIRSTVISIBLELINE`; Etap 2: WebView2 |
| **Prywatność** | `Privacy.tsx` | Strona niestandardowa `privacy` z plikiem `.txt`/`.md` osadzonym w instalatorze |
| **Opcje (folder + skróty)** | `Options.tsx` (`per-user`/`per-machine`, pulpit, menu Start, autostart) | `nsDialogs` + wybór katalogu + checkboxy; `RequestExecutionLevel user` (`per-user`) lub `admin` (`per-machine`) |
| **Sprawdzanie działającej aplikacji** | `running-app.ts` (`tasklist` + `taskkill`) | Wbudowane `nsExec`/`System` (lub helper w `cronazui.dll`): wykrywanie procesu po nazwie `.exe`, dialog „Zamknij / Spróbuj ponownie” w GUI, a w `/S` automatyczne grzeczne zamknięcie (`WM_CLOSE` → `/F`) |
| **Instalacja i rollback** | `run.ts` + `extract.ts` (retry + LIFO rollback) | Sekcja NSIS + śledzenie utworzonych plików/skrótów/kluczy; w razie błędu sprzątanie (`Abort` + czyszczenie w `.onInstFailed`) |
| **Postęp** | `Progress.tsx` (pasek % + fazy) | `instfiles` (lub zdarzenia postępu przesyłane do WebView2) |
| **Skróty** | PowerShell `WScript.Shell` | Natywne `CreateShortcut` (`$DESKTOP\...`, `$SMPROGRAMS\...`) |
| **Panel sterowania** | `reg.exe add` do `HKCU`/`HKLM` | Natywne `WriteRegStr` / `WriteRegDWORD` (z uwzględnieniem `SetRegView 64` dla apek x64) |
| **Deinstalator** | `uninstall.ps1` + `.sha256` + `cmd timeout` | Natywne `WriteUninstaller "$INSTDIR\Uninstall.exe"` + `Section "Uninstall"` (usuwa pliki, skróty, wpis w rejestrze, autostart) |
| **Koniec** | `Finish.tsx` (uruchom aplikację + linki) | `finish` z checkboxem „Uruchom aplikację” i linkami (`ExecShell "open"`) |
| **Tryb cichy** | `/S`, `/D=ŚCIEŻKA`, JSON-Lines | Natywne `/S` i `/D=ŚCIEŻKA` w `exehead/Main.c` + `IfSilent` dla domyślnych opcji i zamykania procesu |
| **Hooki** | `preInstall.ps1` / `postInstall.ps1` | Opcjonalne `File` do `$PLUGINSDIR` + `nsExec::ExecToLog` z ustawionymi zmiennymi środowiskowymi `CRONAZ_*` |
| **Podpisywanie kodu** | `electron-builder` + `signtoolOptions` | Krok w Go CLI po `makensis.exe`: `signtool.exe sign /fd SHA256 /f <pfx> /p <env> /tr <timestampUrl> /td SHA256` (oraz **podpisanie deinstalatora** przez `!uninstfinalize`!) |
| **Pojedyncza instancja** | `app.requestSingleInstanceLock()` | Win32 Mutex przez `System::Call 'kernel32::CreateMutex(...)'` w `.onInit` |

### Ważny detal dla `x64` i podpisu deinstalatora

- Ponieważ NSIS jest 32-bitowy, wpis do rejestru dla aplikacji 64-bitowej (`per-machine`) powinien użyć `SetRegView 64` (i `SetShellVarContext all`), aby pojawiał się w głównym kluczu rejestru, a nie pod `WOW6432Node`.
- Aby `Uninstall.exe` także był podpisany cyfrowo (nie tylko główny `Setup.exe`), w NSIS 3.11 używamy dyrektywy `!uninstfinalize` wywołującej `signtool.exe` na tymczasowym pliku deinstalatora jeszcze przed spakowaniem go do instalatora.

---

## 5. Struktura repozytorium (plan i stan obecny)

```text
cronaz/
├── assets/
│   └── logo.svg              # Logo projektu (źródło: pobrane.svg)
├── cmd/
│   └── cronaz/
│       └── main.go           # CLI builder: `cronaz build -c <config.json>`
├── docs/
│   └── architektura.md       # Ten dokument
├── examples/
│   └── demo/
│       ├── cronaz.json       # Przykładowy config (wskazuje installer/pages)
│       ├── installer/
│       │   ├── assets/       # Teksty licencji i prywatności
│   │   └── pages/        # welcome/license/privacy/options/progress/finish/requirements.html.cronaz
│       └── payload/          # Przykładowe pliki do spakowania
├── tools/
│   └── nsis/                 # Przenośny NSIS 3.11 (ignorowany przez git)
├── third_party/
│   └── nsis/                 # Klon źródeł kichik/nsis (ignorowany przez git)
├── go.mod
└── README.md
```

---

## 6. Kolejne kroki (roadmap)

1. **Zrobione:** klon źródeł NSIS (`third_party/nsis`), przenośny `makensis` 3.11 (`tools/nsis`), `assets/logo.svg`, ten dokument, builder CLI w Go ładujący i pakujący strony HTML z `installer/pages` (wymagane rozszerzenie `.html.cronaz`, zmienne szablonowe + `cronaz-bridge.js` + `manifest.json`), oraz komplet 6 stron `*.html.cronaz` w `examples/demo/installer/pages/`.
2. **Etap 2 — plugin C++ `cronazui.dll` (WebView2, `x86-unicode`):** osadzenie WebView2 w oknie NSIS i podpięcie mostka `window.chrome.webview.postMessage` do realnych akcji NSIS (nawigacja, wybór folderu, start sekcji instalacji, postęp na żywo, uruchomienie aplikacji).
3. **Etap 3 — pełna logika instalacyjna NSIS:** skróty na pulpicie/Menu Start, wpis w Panelu sterowania (`SetRegView 64`), sprawdzanie działającej aplikacji (`tasklist`/mutex), `Uninstall.exe`, podpis `signtool` (`!finalize` / `!uninstfinalize`), ikona `.ico`.
4. **Etap 4 — ergonomia CLI i dystrybucja:** `cronaz init`, `cronaz check`, testy automatyczne (w tym test instalacji/deinstalacji w trybie `/S /D=...`), opcjonalne wsparcie `hooks` i `maintenance`/`update`.
