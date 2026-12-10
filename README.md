# toss

**Polski** · [English](README.en.md)

Prosta apka dzięki, której przeniesiesz plik
 między laptopem a telefonem przez domowe Wi-Fi. Laptop wyświetla kod QR, a telefon otwiera stronę transferu w przeglądarce.
W końcu bez wysyłania sobie na dysk lub przez email! :) 

## Pierwsze uruchomienie

**Wymagania:** Go 1.25 lub nowszy.

Pobierz kod i zbuduj program:

```sh
git clone https://github.com/TheInquisitiveMind/toss.git
cd toss
go build .
```

Przy pierwszym budowaniu Go pobierze zależności projektu. Na macOS i Linuksie uruchamiaj `./toss`. W PowerShellu na Windowsie używaj `.\toss.exe`.

Możesz też zainstalować program jednym poleceniem, bez pobierania kodu:

```sh
go install github.com/TheInquisitiveMind/toss@latest
```

Go zapisze program `toss` w katalogu `~/go/bin` (na Windowsie `%USERPROFILE%\go\bin`). Dodaj ten katalog do zmiennej PATH, a uruchomisz `toss` z dowolnego miejsca. W przykładach poniżej wpisuj wtedy `toss` zamiast `./toss`.

## Z laptopa na telefon

```sh
./toss "bilet na koncert.pdf"
```

Wybierz istniejący plik. Połącz telefon z tą samą siecią Wi-Fi co laptop, zeskanuj kod aparatem i stuknij **Download file**. Pod kodem znajdziesz adres do skopiowania. Jeśli terminal zniekształca QR, otwórz na laptopie ten adres z dopiskiem `/qr.png`. Samo otwarcie strony pozwala sprawdzić nazwę i rozmiar pliku. Dopiero przycisk rozpoczyna transfer.

<img src="img.png" width="250" height="400">


## Z telefonu na laptop

```sh
./toss receive
```

Zeskanuj kod, wybierz zdjęcie lub dokument i stuknij **Send to laptop**. Terminal poda ścieżkę do zapisanego pliku. Domyślne miejsce zapisu to katalog, w którym uruchomiono komendę. Możesz wskazać inny istniejący katalog, np. `./toss receive "$HOME/Downloads"`.

Możesz wysłać z telefonu jeden plik do 512 Mb

## Lokalny asystent MCP
To osobny tryb,
Klient MCP uruchamia program na laptopie przez stdio. Dodaj do konfiguracji klienta wpis serwera `toss`. Podmień obie ścieżki na rzeczywiste, bezwzględne ścieżki do zbudowanego programu i istniejącego katalogu z plikami do udostępniania.

```json
{
  "mcpServers": {
    "toss": {
      "command": "/Users/ola/bin/toss",
      "args": ["mcp", "/Users/ola/Do-wyslania"]
    }
  }
}
```

Na Windowsie możesz podać `"C:\\Tools\\toss.exe"` oraz `"C:\\Users\\Ola\\Do-wyslania"`. Nazwa sekcji konfiguracji zależy od klienta.

Wtedy mozesz poprosic asystenta *„Pokaż mi kod QR do pobrania plan.pdf na telefon”*. Narzędzie `toss_file` przyjmuje `{"path":"plan.pdf"}`. Ścieżka jest względna wobec wybranego katalogu. Asystent otrzymuje obraz QR w formacie PNG i adres dla telefonu. Jeśli klient pokazuje tylko tekst, otwórz dołączony link do obrazu QR na laptopie. Klient MCP powinien pozostać uruchomiony do końca transferu. Asystent może mieć naraz najwyżej trzy aktywne linki. Kolejny utworzy, gdy któryś zostanie użyty lub wygaśnie.

## Sieć i czas transferu

Masz pięć minut na przesłanie. Po udanym wysłaniu pliku z telefonu program od razu zamyka link. Po udanym pobraniu na telefon link działa jeszcze 30 sekund, bo niektóre telefony, np. iPhone, pobierają plik drugi raz, a potem się zamyka. Rozpoczęty transfer może potrwać do 30 minut. 

Jeżeli telefon nie otwiera strony, sprawdź, czy oba urządzenia są w tej samej sieci i czy zapora laptopa zezwala aplikacji na połączenia w sieci prywatnej. Sieć gościnna może izolować urządzenia. Przy kilku kartach sieciowych lub aktywnym VPN ustaw `TOSS_IP` na adres IPv4 interfejsu Wi-Fi laptopa. Przykład dla macOS i Linuksa `TOSS_IP=192.168.1.15 ./toss bilet.pdf`. W PowerShellu ustaw `$env:TOSS_IP = '192.168.1.15'` przed uruchomieniem programu.

Jeśli coś nie działa, uruchom program z `TOSS_DEBUG=1` (w PowerShellu `$env:TOSS_DEBUG = '1'`). Terminal pokaże wtedy każde żądanie telefonu, bez tajnej części adresu.

## Licencja

Program jest udostępniony na licencji MIT. Pełny tekst znajdziesz w pliku [LICENSE](LICENSE).
