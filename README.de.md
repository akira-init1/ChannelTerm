[English](README.md) | [Deutsch](README.de.md) | [Español](README.es.md) | [Français](README.fr.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | [Русский](README.ru.md) | [简体中文](README.zh-CN.md) | [繁體中文](README.zh-TW.md)

# ChannelTerm

**Debuggen Sie Ihr Board mit KI – bleiben Sie im selben Terminal.**

ChannelTerm lässt Sie und Ihren KI-Client ein echtes serielles oder SSH-Terminal teilen. Lesen Sie dieselbe Geräteausgabe, verfolgen Sie KI-Terminalbefehle und bedienen Sie das Board abwechselnd. Es läuft unter Windows, Linux und macOS und bindet externe KI-Clients über MCP an.

Mit GDB kann die KI Haltepunkte setzen, Linux-Programme schrittweise ausführen und Variablen prüfen. Verbinden Sie den seriellen Port unter Windows und starten Sie GDB in WSL2, oder behalten Sie die gemeinsame Konsole, während GDB das Board über Ethernet erreicht. [Debugging-Aufbau wählen](#remote-debugging-mit-gdb).

> Dieses Dokument ist der deutschsprachige Einstieg. Für Verhalten, Optionen und Kompatibilität
> sind das englische [README](README.md), der aktuelle Quellcode und `channelterm --help`
> maßgeblich.

Bei kurzen Boot-Zeitfenstern kann der Host U-Boot unterbrechen und die Eingabeaufforderung prüfen. Exportieren Sie zur Fehleranalyse ein Diagnose-ZIP, optional mit Rohbytes. [U-Boot und Diagnose](docs/getting-started/serial-terminal.md#enter-u-boot-and-export-evidence).

## Warum ChannelTerm?

Lassen Sie Ihr Terminal offen, während die KI dieselbe Geräteverbindung nutzt:

```text
                         +---- Human terminal
                         |
Serial device ---- Session
                         |
                         +---- AI / MCP client
```

Jeder Client liest unabhängig; die KI verbraucht keine Ausgabe, die Sie beobachten. ChannelTerm zeigt KI-Terminaleingaben in Ihrem Terminal an; für externe Debugger gelten eigene [Sichtbarkeitsregeln](#remote-debugging-mit-gdb).

## Möglichkeiten

- **Konsole teilen:** Mensch und KI/MCP verwenden eine serielle oder SSH-Session.
- **Arbeit verfolgen:** KI-Terminalbefehle erscheinen neben der Geräteausgabe.
- **Linux-Programme debuggen:** mit verwaltetem GDB, serieller Brücke oder Netzwerk-GDB.
- **Dateien übertragen:** über die gemeinsame serielle Session mit SHA-256-Prüfung oder über eigene SFTP/SCP-Verbindungen.
- **Mit einem Attach starten:** `channelterm serial PORT` kann den lokalen gemeinsamen Host automatisch erstellen.
- **[Projekte trennen](#zwei-boards-parallel-debuggen)** – Verwalten Sie die seriellen und SSH-Sitzungen jedes Boards auf einem eigenen lokalen MCP-Host.

## Installation

Laden Sie unter [Releases](https://github.com/akira-init1/ChannelTerm/releases) das Archiv für Ihr
Betriebssystem und Ihre Architektur herunter und prüfen Sie es anhand der `SHA256SUMS` derselben
Version. Entpacken Sie es und führen Sie im entpackten Verzeichnis `.\channelterm.exe install`
unter Windows oder `./channelterm install` unter Linux/macOS aus. Fertige Binärdateien benötigen kein Go.

Zum Bauen aus dem Quellcode ist Go 1.26 oder neuer erforderlich. Verwenden Sie eine aktuell
unterstützte Patch-Version und erstellen Sie das Programm im Stammverzeichnis des Repositorys:

```bash
git clone https://github.com/akira-init1/ChannelTerm.git
cd ChannelTerm
go build ./cmd/channelterm
./channelterm install
```

`install` kopiert die laufende Binärdatei in den Standard-Programmpfad des aktuellen Benutzers,
erstellt die Befehle `channelterm` und `cterm`, ergänzt den Benutzer-PATH nur bei Bedarf und erzeugt
eine fehlende minimale Konfiguration. Öffnen Sie nach einer PATH-Änderung ein neues Terminal.
`channelterm uninstall` entfernt die vom Installer verwalteten Befehle und die PATH-Änderung, behält
aber Benutzerdaten. `channelterm uninstall --purge` verlangt eine ausdrückliche Bestätigung, bevor
Konfiguration, Gerätestatus und lokale HTTP-Anmeldedaten gelöscht werden.

Unterstützte Desktop-Ziele sind Windows, Linux und macOS auf amd64/arm64. Weitere Informationen:
[Aus dem Quellcode bauen und installieren](docs/getting-started/build.md), vollständiger Vertrag für
[`install` / `uninstall`](docs/reference/cli.md#install-and-uninstall),
[Konfigurationspfade](docs/reference/configuration.md) sowie
[Build und Tests](docs/development/building-and-testing.md).

## Schnellstart: ein Befehl, ein Terminal

Listen Sie erkannte serielle Geräte, gespeicherte Profile und bei verfügbarem Standard-HTTP-Host
dessen Sessions auf:

```bash
channelterm list
```

Der Host muss nicht laufen. Ist er nicht erreichbar, meldet `list` MCP als offline und zeigt lokale
Geräte und Profile weiterhin an.

Den vollständigen Optionsvertrag finden Sie in der [CLI-Referenz](docs/reference/cli.md#list).

Soll ein KI-Client der Session beitreten, konfigurieren Sie vor dem Verbinden einmalig einen
unterstützten Client:

```bash
channelterm init --mcp
```

Wählen Sie HTTP oder drücken Sie Enter für die HTTP-Vorgabe. Die Konfiguration enthält den lokalen
Bearer-Zugang. Laden oder starten Sie den KI-Client neu, falls er die Änderung nicht sofort erkennt.

Führen Sie anschließend nur den Befehl für Ihre Plattform aus:

```bash
# Windows
channelterm serial COM8 --baud 115200 --label board

# Linux
channelterm serial /dev/ttyUSB0 --baud 115200 --label board

# macOS
channelterm serial /dev/cu.usbserial-110 --baud 115200 --label board
```

Öffnen Sie einen gemeinsamen seriellen Port. Bei Bedarf startet das erste Fenster den lokalen Host.

```text
Shared Session created: SER-1 (0123456789abcdef0123456789abcdef)
```

Gemeinsame SSH- und serielle Verbindungen nutzen standardmäßig `http://127.0.0.1:37099/mcp`. Die Boards bleiben erreichbar, wenn Sie das erste Fenster schließen. Belegt ein anderes Programm `37099`, meldet ChannelTerm einen Fehler.

Zwei Fenster können denselben seriellen Port nutzen. Um `COM8` privat zu öffnen, schließen Sie zuerst die zugehörige gemeinsame Session mit `channelterm close SER-1` und öffnen den Port dann mit `--private`.

`--label board` ist ein optionaler Anzeigename, keine Kennung. Andere Clients müssen `SER-1` oder die
vollständige undurchsichtige Session-ID verwenden.

So speichern Sie beim ersten Verbinden einen Namen. Passen Sie Port und Baudrate an. Verlassen Sie das Fenster mit `Ctrl+] q`. Der zweite Befehl tritt der Sitzung bei oder stellt die Verbindung erneut her.

```bash
channelterm serial COM8 --baud 115200 --save imx6ull
channelterm serial imx6ull
```

Auch beim ersten Speichern bleibt `default` unverändert. `--profile NAME` bleibt privat. Bei Wiederverwendung bleiben Name und Einstellungen erhalten. Die Statuszeilen zeigen Profil, `--label` oder nur den Port.

```text
SER-1 | imx6ull | COM8 | 115200
SER-1 | board | COM8 | 115200
SER-1 | COM8 | 115200
```

### Häufige Abläufe

| Ziel | Befehl |
| --- | --- |
| Serielle Ports auf diesem Computer anzeigen | `channelterm serial list` |
| Gemeinsamen seriellen Port öffnen | `channelterm serial COM8 --baud 115200` |
| Einen unterstützten KI-Client für den gemeinsamen HTTP-Host konfigurieren | `channelterm init --mcp` |
| Host manuell starten | `channelterm mcp --transport http` |
| Vorhandene Sessions auflisten oder ihnen beitreten | `channelterm list --kind session`, danach `channelterm attach SER-1` |
| Eine private serielle Verbindung ohne MCP-Freigabe öffnen | `channelterm serial COM8 --private --baud 115200` |
| Strukturierte Session-Ereignisse beobachten | `channelterm events SER-1` |
| Das geführte Dateiübertragungsmenü in der aktuellen gemeinsamen Verbindung öffnen | `Ctrl+]` und danach `f` drücken |
| Über eine gemeinsame Session senden oder empfangen | `channelterm file send firmware.bin --session SER-1` oder `channelterm file receive /tmp/log.txt ./log.txt --session SER-1` |

Ein dauerhafter Host ist ein separater, lang laufender Prozess. Nachdem
`MCP Streamable HTTP listening on http://127.0.0.1:37099/mcp` erscheint, können andere Shells und
konfigurierte KI-Clients Sessions erstellen oder ihnen beitreten. Keine weitere Ausgabe nach dieser
Bereitschaftsmeldung ist normal. Beenden Sie den Host und alle seine Sessions mit `Ctrl+C`.

Bei normaler Terminalnutzung außerhalb von Dateiübertragung oder Debugger-Übernahme:

```text
Ctrl+C      0x03 an das entfernte Terminal senden
Ctrl+] q    Dieses Fenster trennen
Ctrl+] ?    Lokale Hilfe zu Escape-Befehlen anzeigen
```

Alle lokalen Steuerbefehle stehen in der [CLI-Referenz](docs/reference/cli.md#attach); Client-Einrichtung und durch KI erstellte Sessions beschreibt der [MCP-Workflow](docs/getting-started/mcp-server.md).

Installieren Sie für wiederverwendbare Workflow-Anleitungen den mitgelieferten
[`cterm-serial-debug` Agent Skill](docs/getting-started/mcp-server.md#install-the-bundled-agent-skill)
in einem Agent-Skills-kompatiblen Client. `channelterm init --mcp` konfiguriert MCP-Clients,
installiert den Skill jedoch nicht.

Der HTTP-Host benötigt ein Bearer-Token und lauscht standardmäßig nur auf der Loopback-Adresse. Die
integrierten CLI-Clients lesen das lokale Benutzertoken automatisch. Der Host kann auch
[in einem vertrauenswürdigen LAN lauschen](docs/getting-started/mcp-server.md#listen-on-a-lan).
Entfernte Clients müssen seine erreichbare Adresse verwenden und dasselbe Token im
`Authorization`-Header senden. Stellen Sie den Endpunkt nicht ohne TLS und zusätzliche
Netzwerkzugriffskontrollen in einem nicht vertrauenswürdigen Netzwerk bereit.

## Ein gemeinsames Terminal in der Praxis

Eine verbundene CLI zeigt einen Agent-Befehl als lokalen `AI`-Aktivitätsblock an. `terminal_exec` hält diesen Befehl aus der History eines inaktiven Bash-Prompts heraus. Die folgenden Zeilen bleiben die rohe Terminalausgabe des Geräts. Sobald die kurze Befehls-Lease freigegeben wird, kann der Mensch wieder tippen:

```bash
root@board:~#

──────── AI ────────
[18:52:31] >> echo agent-check
────────────────────
agent-check
root@board:~# echo human-still-here
human-still-here
root@board:~#
```

Die genaue Befehlsausgabe hängt vom angeschlossenen Gerät ab. Der `AI`-Block ist eine lokale Darstellung aus strukturierten Session-Ereignissen; er wird weder in den Byte-Stream des Geräts noch in die gespeicherte Terminalausgabe eingefügt. Rohe Tasteneingaben und interaktive Programme verwenden weiterhin `terminal_write` und behalten das normale History-Verhalten des Geräts bei.

## Gemeinsame SSH-Shell

Mit `channelterm setup key` erstellen Sie den Anmeldeschlüssel für das Board und zeigen den öffentlichen Schlüssel an. Fügen Sie ihn einmal zu `~/.ssh/authorized_keys` des Zielkontos hinzu. SSH, SFTP, SCP und MCP können diesen Schlüssel verwenden. Ein erneuter Aufruf zeigt denselben öffentlichen Schlüssel an.

Wenn Sie sich auf einem Board bereits mit einem anderen privaten Schlüssel anmelden, importieren Sie ihn einmal und binden Sie ihn an Benutzerkonto, Host und SSH-Port. Ersetzen Sie den Windows-Pfad und `board.example` durch Ihre eigenen Werte.

```powershell
channelterm setup key --name vendor_key --import "D:\keys\vendor_ed25519"
channelterm ssh key bind vendor_key root@board.example -p 2222
channelterm ssh root@board.example -p 2222
```

Mit `channelterm list --transport ssh` sehen Sie, welcher Schlüssel bei der nächsten Anmeldung an jedem Ziel verwendet wird. Die Liste umfasst gespeicherte Zuordnungen und aktive gemeinsame SSH-Sitzungen. Zwei Ports desselben Boards können unterschiedliche Schlüssel verwenden.

```text
SSH TARGET               KEY
root@board.example:22    ChannelTerm_ed25519
root@board.example:2222  vendor_key
```

Ein Agent kann dieselben Boards mit `terminal_list_ssh_targets` finden. Wenn Ihre Eingabe erforderlich ist, führen Sie den angezeigten Befehl aus. Mit `channelterm ssh root@board.example -p 2222 --endpoint 37999` verbinden Sie sich über den bereits auf Port `37999` laufenden lokalen Host mit dem SSH-Port `2222` des Boards. `--endpoint` ohne Wert verwendet Port `37099`.

Verbinden Sie sich mit einem autorisierten privaten Schlüssel (verschlüsselte Schlüssel fragen nach einer Passphrase) oder geben Sie auf
Nachfrage Ihr Passwort ein (beides wird nicht gespeichert). Prüfen Sie bei einem unbekannten Server den
angezeigten Fingerabdruck und geben Sie `yes` ein, um seinen öffentlichen Schlüssel in
`<ChannelTerm-Konfigurationsverzeichnis>/ssh/known_hosts` zu speichern. Hat sich der Serverschlüssel geändert, prüfen Sie den neuen Fingerabdruck, bevor Sie den Austausch bestätigen. Die Abfragen benötigen ein interaktives Terminal:

```bash
# Terminal 1: Shell öffnen, dann dort uname -a ausführen.
channelterm ssh user@192.168.1.50
```

Kopieren Sie den angezeigten Befehl `Attach:` in ein zweites Terminal. Der Host vergibt die Nummer. Für andere Hosts ist die Adresse erforderlich. Private Verbindungen haben keinen Beitrittsbefehl.

Ein autorisierter MCP-Client kann SSH mit Benutzername, Host und Port öffnen. Für eine private Shell verwenden Sie `channelterm ssh user@host --private`. Beide Modi nutzen die ChannelTerm-eigene Datei `ssh/known_hosts`. [SSH-Ablauf](docs/getting-started/ssh-terminal.md)

## Zwei Boards parallel debuggen

Board A bleibt auf dem Standard-Host an Port `37099`. Führen Sie für Board B jede Zeile in einem eigenen Terminal aus. Lassen Sie den ersten Befehl weiterlaufen und ersetzen Sie `COM9` und `board-b.example` durch den Anschluss und die Adresse von Board B.

```bash
channelterm mcp --transport http --listen 127.0.0.1:37999
channelterm serial COM9 --baud 1500000 --save rk3588 --endpoint 37999
channelterm ssh root@board-b.example -p 22 --endpoint 37999
channelterm list --endpoint 37999
```

`--listen` startet den Host für B. `--endpoint 37999` wählt `http://127.0.0.1:37999/mcp`. `-p` gibt den SSH-Port des Boards an. Registrieren Sie beide Hosts per HTTP und laden Sie den KI-Client neu.

```bash
channelterm init --mcp --name imx6ull --endpoint 37099
channelterm init --mcp --name rk3588 --endpoint 37999
```

Die Registrierung startet keinen Host. Installieren Sie die Skills einmal. Sie weisen die KI an, nur ein eindeutig bestätigtes Ziel zu wählen und bei Mehrdeutigkeit nachzufragen. Beide Hosts können dasselbe Profil sehen. [MCP](docs/getting-started/mcp-server.md#register-more-than-one-local-host)

Prüfen Sie die Nummern mit `list`. Gibt es zweimal `SER-1`, zeigen Sie mit dem ersten Befehl die Auswahl an und brechen Sie mit `q` ab. Der zweite schließt nur die serielle Sitzung auf B für alle.

```bash
channelterm close SER-1
channelterm close SER-1 --endpoint 37999
```

```text
1  http://127.0.0.1:37099/mcp  SER-1  COM8  imx6ull  115200
2  http://127.0.0.1:37999/mcp  SER-1  COM9  rk3588  1500000
Select a session to close [1-2, q to cancel]
```

Wählen Sie in `channelterm mcp --stop` die Adresse `127.0.0.1:37999`, prüfen Sie die übrigen Sitzungen und bestätigen Sie. Alternativ verwenden Sie `channelterm mcp --stop --endpoint 37999`. A bleibt aktiv. `Ctrl+] q` verlässt nur das aktuelle gemeinsame Fenster.

Nur verwaltbare lokale Hosts werden erkannt. Sitzungen, Nummern und Verlauf sind getrennt. Dasselbe Konto kann Token, Schlüssel und Einstellungen teilen. Getrennte Ports beschränken keine Geräteberechtigungen. [Lokale Hosts verwalten](docs/reference/cli.md#local-host-management)

## Dateien über SSH übertragen

Nutzen Sie SFTP für Dateiübertragung und entfernte Dateiverwaltung oder das klassische SCP für kompatible POSIX-Server:

```bash
channelterm sftp user@192.168.1.50 ls /tmp
channelterm sftp user@192.168.1.50 put ./firmware.bin /tmp/firmware.bin
channelterm sftp user@192.168.1.50 get /tmp/log.txt ./log.txt
channelterm scp user@192.168.1.50 put ./release /tmp/release --recursive
```

Diese Befehle verwenden dieselbe Schlüssel-/Passwortauthentifizierung und Hostprüfung wie SSH,
jedoch eine von Terminal-Sessions unabhängige Verbindung. Das Ersetzen vorhandener Dateien erfordert
`--overwrite`. Verzeichnisregeln, Abbruch und Grenzen beschreibt die
[Dateiübertragung](docs/getting-started/file-transfer.md#sftp-and-scp-over-ssh).

Dateiübertragungen über gemeinsame Terminal-Sessions verwenden ein kleines Linux-Shell-Protokoll.
Separate SSH-Dateiverbindungen verwenden SFTP oder das klassische SCP.

## Dateien über eine gemeinsame Session übertragen

Dieselbe gemeinsame serielle Session kann auch reguläre Dateien und Verzeichnisse übertragen, ohne KI-Client oder separat installierten Übertragungsagenten auf dem Board. Drücken Sie in einem aktiven gemeinsamen `attach` zuerst `Ctrl+]` und dann `f`, um das geführte Sende-/Empfangsmenü zu öffnen. Verzeichnisse verwenden Standard-tar sowie bestätigte, gut abbrechbare Datenblöcke. Dieselben Vorgänge sind als Befehle verfügbar:

```bash
channelterm file send firmware.bin --session SER-1
channelterm file receive /tmp/log.txt ./log.txt --session SER-1
channelterm file send ./build/release /tmp/release --session SER-1
channelterm file receive /var/log/myapp ./myapp --session SER-1
```

Übertragungen benötigen eine wartende Linux-Shell und die im [Dateitransfer-Workflow](docs/getting-started/file-transfer.md) genannten Programme. Sie prüfen SHA-256 und wählen einen neuen Namen, statt ein vorhandenes Ziel zu überschreiben. Während einer Übertragung fragt `Ctrl+C` in einem gemeinsamen Attachment nach einer Abbruchbestätigung; andere Schreibzugriffe bleiben bis zur Bereinigung und Lease-Freigabe gesperrt.

## Remote-Debugging mit GDB

Wählen Sie, wie der Debugger Ihr Linux-Programm erreicht. Jeder Weg benötigt zielkompatible Werkzeuge und passende Symbole.

| Weg | GDB-Verbindung | Konsole / Session während des Debuggings |
| --- | --- | --- |
| [Serielle Brücke](#serielle-gdb-brücke-windows--wsl2) | Workstation-GDB → ChannelTerm → Board-Seriell; Windows/WSL2-Beispiel unten | Bis zur Wiederherstellung für GDB reserviert |
| [Serielle Konsole + TCP](#gemeinsame-serielle-konsole--gdb-über-ethernet) | Workstation-GDB → Board-Netzwerk; WSL2, Linux, Windows oder macOS mit kompatiblem GDB | Für unabhängige Shell-/Log-Arbeit verfügbar |
| [Verwaltetes GDB/MI](docs/getting-started/gdb-debugging.md#managed-native-linux-prerequisites) | MCP steuert GDB; Host, Shell, Werkzeuge und ELF in einer nativen Linux-Umgebung | Ausgewählte Session während des Debuggings reserviert |

### Serielle GDB-Brücke: Windows + WSL2

**Windows verbindet den seriellen Port, WSL2 führt GDB aus, die KI koordiniert das Remote-Debugging.** Der Windows-Host von ChannelTerm hält COM-Port und gemeinsame Session offen. Ein zielkompatibles GDB in WSL2 verbindet sich über den Linux-Helfer `channelterm rsp-client` und die authentifizierte TLS/TCP-Brücke mit dem Linux-gdbserver des Boards.

```mermaid
flowchart LR
    AI["KI-Client"]
    Human["Menschliches Terminal"]
    subgraph Windows
        Host["ChannelTerm Host"]
        COM["COM-Port"]
        Host <--> COM
    end
    subgraph WSL2["WSL2 / Linux"]
        GDB["Zielkompatibles GDB"]
        Helper["Linux channelterm rsp-client"]
        GDB <--> Helper
    end
    Board["Linux-Board / gdbserver"]
    AI -->|"MCP: vorbereiten und verwalten"| Host
    AI -->|"Prozesswerkzeug: GDB-Befehle"| GDB
    Human ---|"attach / KI-Berichte"| Host
    Helper <-->|"TLS/TCP"| Host
    COM <-->|"Serielles RSP"| Board
```

Behalten Sie Windows-Treiber und Linux-Toolchain: Das serielle Gerät bleibt unter Windows, und das Board benötigt keinen Netzwerk-GDB-Port.

1. Konfigurieren Sie den KI-Client unter Windows mit `channelterm init --mcp` (HTTP) und verbinden Sie das Board, etwa mit `channelterm serial COM8 --baud 115200`. Verwenden Sie bestätigte serielle Einstellungen und lassen Sie den zugehörigen Host laufen.
2. Sichern Sie gemäß den [Vorbereitungsschritten](docs/getting-started/gdb-debugging.md#prepare-and-open) den TTY-Zustand, bereiten Sie einen kompatiblen `gdbserver --once stdio` auf dem Board vor und rufen Sie `debug_bridge_start` über MCP auf. Für GDB in WSL2 benötigt die KI zusätzlich ein Werkzeug zur Prozessausführung.
3. Nutzen Sie in WSL2 Linux-ChannelTerm, zielkompatibles GDB und das passende ELF. Speichern Sie den geheimen Verbindungsdeskriptor als `bridge.json` im WSL-Dateisystem (`chmod 600`). Netzwerk und Pfade erklärt die [WSL2-Anleitung](docs/getting-started/gdb-debugging.md#connect-independent-gdb-from-wsl2). Ersetzen Sie unten den Dateipfad:

```text
(gdb) target remote | channelterm rsp-client --connection /home/EXAMPLE/private/bridge.json
(gdb) break main
(gdb) continue
(gdb) next
(gdb) backtrace
(gdb) detach
```

4. Unter Windows zeigen `channelterm gdb-list` und `channelterm gdb-list --json` Brückenports und Zustände. Prüfen Sie nach GDB detach, dass das Board wieder in der Shell ist, und rufen Sie `debug_bridge_restore` mit dem gesicherten TTY-Zustand auf, um das gemeinsame Terminal weiterzuverwenden.

Bei dieser seriellen Brücke kann die KI tatsächliche Befehle und Beobachtungen mit `debug_bridge_report` im angehängten Terminal melden. Die Einträge sind als KI-Berichte gekennzeichnet, nicht als vollständiges automatisches GDB-Protokoll.

### Gemeinsame serielle Konsole + GDB über Ethernet

Die serielle Konsole bleibt für gemeinsame Logs und Shell-Arbeit verfügbar, während GDB das Netzwerk nutzt. Serieller Host und GDB können auf demselben oder auf verschiedenen Rechnern laufen; Treiber und Ziel-Toolchain lassen sich unabhängig wählen.

```mermaid
flowchart LR
    AI["KI-Client"]
    Human["Menschliches Terminal"]
    Host["ChannelTerm Host"]
    GDB["Workstation-GDB: WSL2 / Linux / Windows / macOS"]
    subgraph Board["Linux-Board"]
        Console["Serielle Shell / Logs"]
        Server["gdbserver"]
    end
    Human ---|"attach"| Host
    AI -->|"MCP"| Host
    AI -->|"Prozesswerkzeug: GDB-Befehle"| GDB
    Host <-->|"Seriell"| Console
    GDB <-->|"TCP / Ethernet"| Server
```

Soll die serielle Shell weiter Befehle annehmen, führen Sie gdbserver unabhängig von dieser interaktiven Shell aus. Laden Sie das passende ELF in das Workstation-GDB und verbinden Sie sich wie unten über ein beschränktes Netzwerk (`TARGET_IP` und Port ersetzen). Der [Workflow für serielle Konsole + TCP](docs/getting-started/gdb-debugging.md#shared-serial-console-with-tcp-gdb) beschreibt Zielstart, Programmein-/ausgabe und SSH-Tunnel.

```text
(gdb) target remote TARGET_IP:2345
```

Dieser TCP-Weg verbindet sich direkt mit gdbserver, ohne `rsp-client` oder `debug_bridge_*`. Mensch und KI sehen die gemeinsame serielle Aktivität; externe GDB-Befehle und Ergebnisse bleiben in der Debugger-Ausgabe und werden nicht automatisch ins serielle Terminal gespiegelt.

CI prüft verwaltetes GDB/MI und die externe Brücke mit echtem GDB/gdbserver auf Linux-PTYs. Einrichtung, Kompatibilität, SSH-Alternativen und Wiederherstellung beschreibt der [vollständige Workflow](docs/getting-started/gdb-debugging.md).

## Funktionsweise

```text
Human CLI -----+
               +--> Session Host --> Session <--> Channel <--> Serial / SSH endpoint
AI via MCP ----+                         |
                                        +-- retained output, activity, events
                                        `-- serialized writes
```

Der Session Host besitzt die Verbindungen und verwaltet die Session-Lebensdauer. Ein Serial oder SSH Transport stellt einen protokollneutralen Channel her; die Session liest diesen Channel, hält Ausgabe, Aktivität und Ereignisse begrenzt im Speicher und serialisiert Schreibzugriffe. CLI- und MCP-Adapter nutzen dasselbe Core-Verhalten. Darstellung wie Hervorhebung und der `AI`-Aktivitätsblock bleibt außerhalb der gespeicherten Terminaldaten.

Leser haben unabhängige Cursor. Rohe Schreibzugriffe werden serialisiert, koordinieren aber nicht die Bedeutung von Shell-Befehlen. Application-Leases sperren andere Schreiber vorübergehend während Befehlsausführung, Übertragungen und Debugging. Siehe [gemeinsame Sessions](docs/getting-started/shared-session.md) für Besitz und Nebenläufigkeit.

Verweise wie `SER-1` gelten nur für den jeweiligen Host. Wird er beendet, schließen sich seine Sessions. [Architekturübersicht](docs/architecture/overview.md)

## Konfiguration

`config.toml` enthält benutzerverwaltete serielle Profile und die Verbindungsrichtlinie.
`state.json` ist der von ChannelTerm verwaltete Gerätestatus. `http-auth-token` ist das Geheimnis zur
Authentifizierung von MCP-HTTP-Clients; geben Sie es nicht weiter und committen Sie es nicht.

```powershell
# Ein serielles Profil speichern und wiederverwenden.
channelterm serial COM8 --baud 115200 --save imx6ull
channelterm serial imx6ull

# Für diesen Vorgang eine andere config.toml verwenden.
channelterm serial --config ./channelterm.toml --profile imx6ull
```

Häufige Optionen sind `--profile`, `--save`, `--config`, `--port` und `--baud`. Der MCP-Host
unterstützt außerdem `--connection-policy ask|auto|deny`. `--config` ändert nur die ausgewählte
`config.toml`, nicht die standardmäßigen Dateien `state.json` oder `http-auth-token`. Siehe
[Serielle Profile](docs/getting-started/serial-profiles.md) und
[Konfigurationsreferenz](docs/reference/configuration.md).

## Dokumentation

- [Dokumentationsindex](docs/README.md)
- [Seriellen Terminalablauf verwenden](docs/getting-started/serial-terminal.md)
- [SSH-Shell verwenden](docs/getting-started/ssh-terminal.md)
- [Eine Session teilen](docs/getting-started/shared-session.md)
- [Dateiübertragungsablauf](docs/getting-started/file-transfer.md)
- [MCP-Server](docs/getting-started/mcp-server.md)
- [GDB-Debugging](docs/getting-started/gdb-debugging.md)
- [CLI-Referenz](docs/reference/cli.md)
- [MCP-Werkzeugreferenz](docs/reference/mcp-tools.md)
- [Kennungen und Referenzen](docs/reference/identifiers.md)
- [Architekturübersicht](docs/architecture/overview.md)

Für genaue Befehlsoptionen und Standardwerte ist die `--help`-Ausgabe des laufenden Programms maßgeblich.

## Ausblick

Serielle Verbindungen und SSH-PTY-Shells sind implementierte Transports; dedizierte SFTP- und ältere SCP-Dateiclients stehen ebenfalls bereit. Beliebiges SSH exec, Telnet und stärkere Koordination mehrerer Schreiber bleiben zukünftige Richtungen, keine implementierten Funktionen oder Release-Zusagen.

ChannelTerm implementiert derzeit weder JTAG/OpenOCD noch virtuelle serielle Geräte, eine integrierte KI oder Multi-Agent-Orchestrierung.

## Lizenz

ChannelTerm steht unter der [Apache License 2.0](LICENSE).
