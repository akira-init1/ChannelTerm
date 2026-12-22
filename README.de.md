[English](README.md) | [Deutsch](README.de.md) | [Español](README.es.md) | [Français](README.fr.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | [Русский](README.ru.md) | [简体中文](README.zh-CN.md) | [繁體中文](README.zh-TW.md)

# <img src="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/logo/channelterm-logo-12-channels.svg" width="44" height="44" align="absmiddle" alt=""> ChannelTerm

[![Release](https://img.shields.io/github/v/release/akira-init1/ChannelTerm)](https://github.com/akira-init1/ChannelTerm/releases/latest)
[![Go](https://img.shields.io/github/go-mod/go-version/akira-init1/ChannelTerm)](go.mod)
[![License](https://img.shields.io/github/license/akira-init1/ChannelTerm)](LICENSE)
[![CI](https://github.com/akira-init1/ChannelTerm/actions/workflows/ci.yml/badge.svg)](https://github.com/akira-init1/ChannelTerm/actions/workflows/ci.yml)

**Debuggen Sie Ihr Board mit KI – bleiben Sie im selben Terminal.**

ChannelTerm lässt Sie und Ihren KI-Client ein echtes serielles oder SSH-Terminal teilen. Lesen Sie dieselbe Geräteausgabe, verfolgen Sie KI-Terminalbefehle und bedienen Sie das Board abwechselnd. Es läuft unter Windows, Linux und macOS und bindet externe KI-Clients über MCP an.

> Dieses Dokument ist der deutschsprachige Einstieg. Für Verhalten, Optionen und Kompatibilität
> sind das englische [README](README.md), der aktuelle Quellcode und `channelterm --help`
> maßgeblich.

[Demos](#demos) · [Installation und Deinstallation](#installation-und-deinstallation) · [Schnellstart](#schnellstart) · [⭐ KI-Client einrichten](#ai-client) · [Mehrere Boards auf einem Host debuggen](#mehrere-boards-auf-einem-host-debuggen) · [Sitzungen mit getrennten Hosts isolieren](#sitzungen-mit-getrennten-hosts-isolieren) · [Dateiübertragung](#dateiübertragung) · [Remote-Debugging mit GDB](#remote-debugging-mit-gdb)

<a id="demos"></a>

## Ein Terminal mit der KI teilen

Beide Demos spielen Beispieldaten in nativen Terminals ab. Der Block `AI` kennzeichnet Befehle der KI. Ihre Befehle geben Sie am Shell-Prompt ein.

### Von der seriellen Verbindung zu SSH · Windows Terminal × Jetson Nano

1. Verbinden Sie sich mit `COM4`. Die KI prüft mit `uname -m` die Prozessorarchitektur. Geben Sie anschließend `hostname` ein.
2. Drücken Sie `Ctrl+]` und dann `q`, um die Sitzung zu verlassen. Verbinden Sie sich nach `Detached.` im selben PowerShell-Fenster per SSH mit dem Board.
3. Die KI prüft `eth0`, dann fragen Sie die IPv4-Adresse ab. In der Statusleiste wird aus `SER-1` die neue Sitzung `SSH-1`.

<p align="center">
  <a href="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-windows-jetson-nano-serial-ssh.gif"><img src="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-windows-jetson-nano-serial-ssh.gif" width="720" alt="Von der seriellen Verbindung zu SSH · Windows Terminal × Jetson Nano"></a>
</p>

### Fehlersuche beim Kameratreiber · VS Code × i.MX 95

1. Übertragen Sie das Diagnoseskript `probe.sh` über die serielle Verbindung auf das Board.
2. Die KI führt das Skript aus und erkennt, dass die Chip-ID des IMX219 nicht gelesen werden konnte. Die Treiberprüfung gibt `unbound` aus. Es ist kein Treiber gebunden.
3. Laden Sie `probe.log` herunter. Bei beiden Übertragungen zeigt `MATCH` an, dass die SHA-256-Prüfsummen auf beiden Seiten übereinstimmen.

<p align="center">
  <a href="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-vscode-imx95-kernel.gif"><img src="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-vscode-imx95-kernel.gif" width="720" alt="Fehlersuche beim Kameratreiber · VS Code × i.MX 95"></a>
</p>

<details>
<summary>KI-Befehle und Shell-Verlauf</summary>

Die Ausgabe hängt vom Gerät ab. Die CLI erzeugt den lokalen `AI`-Block aus Session-Ereignissen. Der Block erscheint weder im Bytestrom des Geräts noch in der gespeicherten Terminalausgabe.

Am freien Bash-Prompt hält `terminal_exec` den KI-Befehl aus dem Verlauf der aktuellen Shell heraus. Bei direkten Tasteneingaben und interaktiven Programmen behält `terminal_write` das übliche Verhalten des Geräts für Echo und Befehlsverlauf bei.

</details>

## Hauptfunktionen

| Aufgabe | Möglichkeiten |
| --- | --- |
| [Linux-Programme debuggen](#remote-debugging-mit-gdb) | Nutzen Sie verwaltetes GDB, eine serielle Brücke oder GDB über das Netzwerk. |
| [Kernel-Diagnose](#ai-client) | Untersuchen Sie mit [`cterm-kernel-debug`](.agents/skills/cterm-kernel-debug/SKILL.md) Bootprobleme, Treiberfehler und Kernel-Abstürze. |
| [Dateiübertragung](#dateiübertragung) | Prüfen Sie serielle Übertragungen mit SHA-256 oder verwenden Sie separate SFTP/SCP-Verbindungen. |
| [Mehrere Boards](#sitzungen-mit-getrennten-hosts-isolieren) | Weisen Sie jedem Board einen eigenen lokalen MCP-Host zu und wählen Sie Ziele auf mehreren Hosts mit denselben [Skills](#wie-die-ki-ein-gerät-auswählt) aus. |

Bei kurzen Boot-Zeitfenstern kann der Host U-Boot unterbrechen und die Eingabeaufforderung prüfen. Exportieren Sie zur Fehleranalyse ein Diagnose-ZIP, optional mit Rohbytes. [U-Boot und Diagnose](docs/getting-started/serial-terminal.md#enter-u-boot-and-export-evidence).

## Installation und Deinstallation

### Unterstützte Plattformen

| System | Mindestversion | Architektur |
| --- | --- | --- |
| Windows | 10 / Server 2016 | `amd64` · `arm64` |
| Linux | Kernel 3.2 | `amd64` |
| Linux | Kernel 3.7 | `arm64` |
| macOS | 12 Monterey | `amd64` (Intel) · `arm64` (Apple silicon) |

Diese [Mindestversionen](docs/development/building-and-testing.md#minimum-host-os-versions) gelten für den Rechner, auf dem eine mit Go 1.26.x erstellte ChannelTerm-Version läuft. Das Board kann ein anderes Betriebssystem verwenden.

### Download

Laden Sie das passende Archiv unter [Releases](https://github.com/akira-init1/ChannelTerm/releases/latest) herunter. Im Dateinamen steht `<version>` für die Version ohne `v` und `<arch>` für `amd64` oder `arm64`.

| System | Archiv |
| --- | --- |
| Windows | `channelterm_<version>_windows_<arch>.zip` |
| Linux | `channelterm_<version>_linux_<arch>.tar.gz` |
| macOS | `channelterm_<version>_macos_<arch>.tar.gz` |

Prüfen Sie das Archiv mit `SHA256SUMS` aus demselben Release und entpacken Sie es.

### Installation

Führen Sie im entpackten Verzeichnis den Befehl für Ihr System aus. Sie müssen die Datei weder umbenennen noch Go installieren.

**Windows**

```powershell
.\channelterm.exe install
```

**Linux / macOS**

```bash
./channelterm install
```

Öffnen Sie ein neues Terminal und prüfen Sie die Installation mit `cterm version`. Für Ihr Benutzerkonto stehen `channelterm` und die Kurzform `cterm` zur Verfügung.

[Aus dem Quellcode bauen](docs/getting-started/build.md) · [Installationsoptionen](docs/reference/cli.md#install-and-uninstall)

### Deinstallation

Entfernen Sie die installierten Befehle und den vom Installer hinzugefügten PATH-Eintrag. Ihre Daten bleiben erhalten.

```bash
cterm uninstall
```

Um auch die Standardkonfiguration, den Gerätestatus und das lokale HTTP-Token zu löschen, führen Sie den folgenden Befehl aus und bestätigen Sie die Abfrage. SSH-Schlüsseldateien und Registrierungen in KI-Clients bleiben erhalten.

```bash
cterm uninstall --purge
```

## Schnellstart

Wählen Sie die serielle Verbindung oder SSH. Beim Verbinden startet bei Bedarf der lokale Standard-Host.

| Befehl | Anzeige im Terminal |
| --- | --- |
| `cterm serial list` | Erkannte serielle Anschlüsse und gespeicherte Profile |
| `cterm ssh list` | Aktive SSH-Sitzungen und gespeicherte Ziele |
| `cterm list` | Lokale Geräte, gespeicherte Profile und aktive Sitzungen |

### Serielle Verbindung

Wählen Sie den Befehl für Ihr System und passen Sie Port und Baudrate an. Die Einstellungen werden als `imx6ull` gespeichert.

| OS | Befehl |
| --- | --- |
| Windows | `cterm serial COM8 --baud 115200 --save imx6ull` |
| Linux | `cterm serial /dev/ttyUSB0 --baud 115200 --save imx6ull` |
| macOS | `cterm serial /dev/cu.usbserial-110 --baud 115200 --save imx6ull` |

Mit `Ctrl+] q` lösen Sie das Fenster von der Sitzung. `cterm serial` zeigt erkannte Ports und gespeicherte Profile an. Mit `cterm serial imx6ull` treten Sie der Sitzung wieder bei oder verbinden das Gerät neu. Für eine private Verbindung an einem freien Port verwenden Sie `--private`.

```text
imx6ull  SER-1 | COM8 | 115200                  Ctrl+] Menu
```

### SSH

Ersetzen Sie Benutzer und Adresse. SSH verwendet standardmäßig Port `22`. Mit `-p 2222` wählen Sie einen anderen Port. Prüfen Sie den Fingerabdruck, bevor Sie einen neuen oder geänderten Serverschlüssel akzeptieren. Geben Sie Passwörter nur im Terminal ein.

```bash
cterm ssh root@192.0.2.8
```

In kompatiblen Terminals scrollt die Ausgabe über einer festen Statuszeile.

```text
SSH-1  root@192.0.2.8:22                        Ctrl+] Menu
```

Mit `--label imx6ull` erscheint ein Name vor der Sitzungsreferenz. Um das SSH-Ziel erneut zu verwenden, speichern Sie die Verbindung mit `Ctrl+] s` als `imx6ull`. Beim nächsten Mal genügt `cterm ssh imx6ull`.

Mit `cterm ssh root@192.0.2.8 --private` öffnen Sie eine private Shell, der andere Clients nicht beitreten können.

### Sitzung verlassen, behalten und wieder öffnen

Öffnen Sie das Menü mit `Ctrl+]` und trennen Sie das Fenster mit `q`.

**Soll ein Agent die Verbindung übernehmen?** Drücken Sie `Ctrl+]`, schalten Sie mit `k` auf `Keep: On` und drücken Sie `q`. Mit `cterm list -i` wählen Sie die Sitzung über ↑↓ aus und treten mit Enter wieder bei. In der Liste schaltet `k` die Aufbewahrung um, `x` schließt nach Bestätigung für alle und `q` verlässt die Liste.

| Ziel | Befehl |
| --- | --- |
| Grund für den Weiterbetrieb des Hosts prüfen | `cterm mcp status` oder `cterm mcp status --watch` |
| Einstellungen für den nächsten Start anzeigen | `cterm mcp config show` |
| Eine Sitzung behalten oder freigeben | `cterm keep SER-1` oder `cterm unkeep SER-1` |
| 30 Sekunden zum erneuten Beitritt lassen | `cterm mcp config set idle-timeout 30` |
| Leerlauf für vom Agenten geöffnete Sitzungen auf jedem bei Bedarf gestarteten Host bis zum ersten Terminalzugriff (Standard 300 Sekunden) | `cterm mcp config set agent-idle-timeout 300` |
| Getrennte Sitzungen immer behalten | `cterm mcp config set keep-detached true` |
| Sitzungen nach dem Trennen wieder automatisch schließen (Standard) | `cterm mcp config set keep-detached false` |
| Wartezeit auf 0 Sekunden zurücksetzen (Standard) | `cterm mcp config set idle-timeout 0` |

- **v0.5.0** Nach dem Trennen des letzten Fensters laufen Host und Sitzung weiter. Der serielle Port bleibt belegt oder die SSH-Verbindung bleibt offen.
- **v0.6.0** Standardmäßig gibt der bei Bedarf gestartete Host beim Schließen des letzten Fensters sofort den Port frei oder trennt SSH und beendet sich, wenn nichts mehr läuft. Bei laufenden Aufgaben bietet `Ctrl+] q` drei Optionen. `q` trennt die Verbindung, `k` behält sie beim Verlassen bei und `Esc` bricht ab. Direktes Schließen überspringt die Warnung und kann ohne Keep Aufgaben unterbrechen.

`idle-timeout` legt die Wartezeit ab Beginn der Inaktivität fest. Bei `0` (Standard) wird die Sitzung sofort geschlossen. Bei `30` bleiben 30 Sekunden zum erneuten Beitritt. Änderungen gelten ab dem nächsten Host-Start. Manuell oder bei Anmeldung oder Systemstart gestartete Hosts bleiben aktiv.

[Sitzungen verwalten (`cterm list --interactive`)](docs/reference/cli.md#list) · [Einstellungen](docs/reference/configuration.md#automatic-host-lifetime)

### In einem weiteren Terminal beitreten

Verwenden Sie die Kennungen aus `cterm list` oder kopieren Sie den angezeigten Befehl unter `Attach:`. Wählen Sie eine der beiden Varianten.

```bash
cterm attach SER-1
cterm attach SSH-1
```

**Tastenkürzel außerhalb von Übertragungen und Debugging**

```text
Ctrl+C      0x03 an das entfernte Terminal senden
Ctrl+]      Terminalmenü öffnen
Ctrl+] b    Baudrate nach Bestätigung sofort ändern, ohne zu speichern
Ctrl+] e    Zeichenkodierung für dieses Fenster auswählen
Ctrl+] n    Nur den Alias der laufenden Sitzung ändern
Ctrl+] s    Verbindung prüfen und in config.toml speichern
Ctrl+] k    Sitzung vorübergehend behalten
Ctrl+] x    Schließen für alle bestätigen
Ctrl+] q    Dieses Fenster trennen
Ctrl+] ?    Lokale Hilfe zu Escape-Befehlen anzeigen
```

Bei einer Verbindung ohne Alias drücken Sie `Ctrl+] s`, geben bei `Alias>` den Namen `imx6ull` ein und drücken die Eingabetaste zur Vorschau. Drücken Sie erneut die Eingabetaste zum Speichern oder Esc zum Abbrechen. `Modified` zeigt an, dass die aktuellen Einstellungen vom gespeicherten Profil abweichen. Prüfen Sie die Änderungen und drücken Sie `y` zum Aktualisieren. [Beispiel für das serielle Menü](docs/getting-started/serial-terminal.md#save-a-connection-from-the-menu)

Beim Überschreiben eines Profils oder Ändern der gemeinsamen Baudrate bestätigt `y` die Änderung, Esc bricht ab. Die Eingabetaste lässt die Vorschau geöffnet. `Unavailable` bedeutet, dass das Profil nicht geprüft werden konnte.

### Host im Hintergrund und Autostart

| Modus | Einsatz | Start |
| --- | --- | --- |
| Bei Bedarf (Standard) | Gelegentliches Debuggen mit automatischem Beenden bei Inaktivität | Seriell oder per SSH verbinden |
| Im Hintergrund | Ein Agent soll sich auch nach dem Schließen des Terminals verbinden können | Bei gestopptem Host `cterm mcp start` |
| Bei Anmeldung | Automatisch bei jeder Anmeldung starten | `cterm mcp autostart enable` |
| Beim Systemstart | Unbeaufsichtigt ohne Anmeldung starten | `cterm mcp autostart enable --boot` |

Mit `cterm mcp status` prüfen Sie den laufenden Host. Mit `cterm mcp stop` beenden Sie ihn und alle Sitzungen.

Führen Sie zuerst `cterm install` aus und wählen Sie einen Autostartmodus. Ersetzen Sie `enable` durch `status` zum Prüfen oder `disable` zum Deaktivieren. [Der Start beim Hochfahren erfordert Administratorrechte](docs/reference/cli.md#host-autostart).

<a id="ai-client"></a>

## ⭐ KI-Client einrichten

```bash
cterm init --mcp
```

Wählen Sie HTTP mit der Eingabetaste und laden Sie die erkannten Clients neu (Codex, Claude Code, OpenCode oder Zoo Code). Behandeln Sie die erzeugte Konfiguration vertraulich. Die Registrierung startet keinen Host und installiert keine Skills.

Wählen Sie `3` für gemeinsames stdio. Ist der Host offline, bitten Sie den Agenten, `host_start` aufzurufen, und bestätigen Sie den einmaligen Start im Client. Unterstützt der Client keine Bestätigung, führen Sie lokal `cterm mcp start` aus.

[Installieren Sie die benötigten Skills](docs/getting-started/mcp-server.md#install-the-bundled-agent-skill) einmal pro Client, auch wenn er mehrere Hosts nutzt.

| Skill | Aufgabe |
| --- | --- |
| [`cterm-serial-debug`](.agents/skills/cterm-serial-debug/SKILL.md) | Eine gemeinsam genutzte serielle Konsole untersuchen |
| [`cterm-ssh-debug`](.agents/skills/cterm-ssh-debug/SKILL.md) | SSH-Ziel finden und Shell öffnen oder wiederverwenden |
| [`cterm-file-transfer`](.agents/skills/cterm-file-transfer/SKILL.md) | Dateien per CLI übertragen und prüfen |
| [`cterm-gdb-debug`](.agents/skills/cterm-gdb-debug/SKILL.md) | GDB-Verbindung auswählen und ein Linux-Programm debuggen |
| [`cterm-kernel-debug`](.agents/skills/cterm-kernel-debug/SKILL.md) | Linux-Startprobleme, Treiberfehler und Kernelabstürze untersuchen |

Der Standard-Host lauscht auf `127.0.0.1:37099` und erfordert ein Token. Sichern Sie [LAN-Verbindungen](docs/getting-started/mcp-server.md#listen-on-a-lan) mit TLS und Zugriffsbeschränkungen.

Zeigt der Client [HTTP 401 Unauthorized](docs/getting-started/mcp-server.md#troubleshoot-http-401) an, prüfen Sie den gewählten MCP-Endpunkt und das Bearer-Token.

## Mehrere Boards auf einem Host debuggen

Ein Host verwaltet fünf unabhängige Sitzungen für vier Geräte. Sie und die KI können `SSH-1` gemeinsam nutzen, während die serielle Konsole (`SER-1`) von Gerät A geöffnet bleibt.

```mermaid
%%{init: {'flowchart': {'wrappingWidth': 320}}}%%
flowchart LR
    A["Device A"]
    B["Device B"]
    C["Device C"]
    D["Device D"]

    A1["Serial (COM4 | /dev/ttyUSB0)"]
    A2["SSH (192.168.1.50:22)"]
    B1["Serial (COM5 | /dev/ttyUSB1)"]
    C1["SSH (192.168.1.51:22)"]
    D1["SSH (192.168.1.52:2222)"]

    subgraph Host["ChannelTerm Session Host"]
        S1["SER-1"]
        S2["SSH-1"]
        S3["SER-2"]
        S4["SSH-2"]
        S5["SSH-3"]
        M["Session Manager"]
    end

    A <--> A1 <--> S1
    A <--> A2 <--> S2
    B <--> B1 <--> S3
    C <--> C1 <--> S4
    D <--> D1 <--> S5

    S1 <--> M
    S2 <--> M
    S3 <--> M
    S4 <--> M
    S5 <--> M

    M <--> H["Human Terminal"]
    M <--> AI["AI / MCP Client"]
```

Jeder Client liest unabhängig; die KI verbraucht keine Ausgabe, die Sie beobachten. ChannelTerm zeigt KI-Terminaleingaben in Ihrem Terminal an; für externe Debugger gelten eigene [Sichtbarkeitsregeln](#remote-debugging-mit-gdb).

## Sitzungen mit getrennten Hosts isolieren

Ein Host genügt, um mehrere Boards gleichzeitig zu debuggen. Um die Sitzungen pro Projekt zu trennen, starten Sie für jedes Projekt einen lokalen MCP-Host auf einem eigenen Port. Die Hosts können weiterhin Konfiguration und Zugangsdaten gemeinsam nutzen. Verschiedene Ports allein beschränken den Zugriff nicht.

```mermaid
%%{init: {'flowchart': {'wrappingWidth': 320}}}%%
flowchart LR
    subgraph A["Host A · 127.0.0.1:37099"]
        AS["SER-1 (COM8)"]
        AH["SSH-1 (192.0.2.8:22)"]
    end
    subgraph B["Host B · 127.0.0.1:37999"]
        BS["SER-1 (COM9)"]
        BH["SSH-1 (board-b.example:22)"]
    end
    AI["AI / MCP Client"] <--> RA["channelterm"] <--> A
    AI <--> RB["channelterm_rk3588"] <--> B
```

Board A bleibt auf dem Standard-Host an Port `37099`. Führen Sie für Board B jede Zeile in einem eigenen Terminal aus. Lassen Sie den ersten Befehl weiterlaufen und ersetzen Sie `COM9` und `board-b.example` durch den Anschluss und die Adresse von Board B.

```bash
cterm mcp --transport http --listen 127.0.0.1:37999
cterm serial COM9 --baud 1500000 --save rk3588 --endpoint 37999
cterm ssh root@board-b.example -p 22 --endpoint 37999
cterm list --endpoint 37999
```

`--listen` startet den Host für B. `--endpoint 37999` wählt `http://127.0.0.1:37999/mcp`. `-p` gibt den SSH-Port des Boards an.

Ist A bereits als `channelterm` registriert, fügen Sie nur B per HTTP hinzu und laden Sie den Client neu. [Benannte Registrierungen](docs/getting-started/mcp-server.md#register-more-than-one-local-host)

```bash
cterm init --mcp --name rk3588 --endpoint 37999
```

### Wie die KI ein Gerät auswählt

Die Skills weisen die KI an, Gerät und Verbindungsart vor dem Lesen zu prüfen. Ein Registrierungsname oder ein gespeicherter Alias allein identifiziert keine aktive Sitzung.

| Anfrage oder Ereignis | Erwartetes Verhalten |
| --- | --- |
| Serielle Konsole von `rk3588` lesen | Den Alias mit `COM9` abgleichen und nur die bestätigte Sitzung auf B lesen. |
| `SER-1` lesen | Vor dem Lesen erfragen, welcher Host gemeint ist. |
| SSH nur mit seriellem Alias anfordern | Nach dem SSH-Ziel fragen und andere Shells unberührt lassen. |
| Host B ist offline | Anhalten und B nach der Rückkehr erneut prüfen. A bleibt unberührt. |

### Sitzung schließen oder Host stoppen

Prüfen Sie die Nummern mit `list`. Gibt es zweimal `SER-1`, zeigen Sie mit dem ersten Befehl die Auswahl an und brechen Sie mit `q` ab. Der zweite schließt nur die serielle Sitzung auf B für alle.

```bash
cterm close SER-1
cterm close SER-1 --endpoint 37999
```

```text
1  http://127.0.0.1:37099/mcp  SER-1  COM8  imx6ull  115200
2  http://127.0.0.1:37999/mcp  SER-1  COM9  rk3588  1500000
Select a session to close [1-2, q to cancel]
```

Wählen Sie in `cterm mcp --stop` die Adresse `127.0.0.1:37999`, prüfen Sie die übrigen Sitzungen und bestätigen Sie. Alternativ verwenden Sie `cterm mcp --stop --endpoint 37999`. A bleibt aktiv.

Nur verwaltbare lokale Hosts werden erkannt. Sitzungen, Nummern und Verlauf sind getrennt. Dasselbe Konto kann Token, Schlüssel und Einstellungen teilen. Getrennte Ports beschränken keine Geräteberechtigungen. [Lokale Hosts verwalten](docs/reference/cli.md#local-host-management)

## SSH-Schlüssel

### Standardschlüssel

Mit `cterm setup key` erstellen Sie den Anmeldeschlüssel für das Board und zeigen den öffentlichen Schlüssel an. Fügen Sie ihn einmal zu `~/.ssh/authorized_keys` des Zielkontos hinzu. SSH, SFTP, SCP und MCP können diesen Schlüssel verwenden. Ein erneuter Aufruf zeigt denselben öffentlichen Schlüssel an.

ChannelTerm speichert Schlüsseldateien unter `ssh/identities/` im [Konfigurationsverzeichnis](docs/reference/configuration.md#paths). Unter Windows ist das `%APPDATA%\channelterm\ssh\identities\`.

Der private Standardschlüssel heißt `ChannelTerm_ed25519`, der öffentliche `ChannelTerm_ed25519.pub`. Ein Eintrag in `config.toml` ist dafür nicht erforderlich. Kopieren Sie nur den öffentlichen Schlüssel auf das Board.

### Vorhandenen Schlüssel importieren (optional)

Akzeptiert das Board bereits einen anderen Schlüssel, ersetzen Sie den Windows-Pfad und `board.example` im Beispiel. `--import` kopiert den Schlüssel als `vendor_key` nach `ssh/identities/` und lässt die Quelldatei unverändert. `cterm ssh key bind` speichert in `config.toml` für die Kombination aus Konto, Host und Port nur den Schlüsselnamen.

```powershell
cterm setup key --name vendor_key --import "D:\keys\vendor_ed25519"
cterm ssh key bind vendor_key root@board.example -p 2222
```

### Schlüsselauswahl bei der Anmeldung

Ein explizites `-i PATH` hat Vorrang vor einer passenden Zuordnung. Ohne beides verwendet ChannelTerm den Standardschlüssel. Fehlt dieser, kann das lokale Terminal nach einem Passwort fragen, sofern der Server dies zulässt. Fehlt dagegen ein zugeordneter Schlüssel, schlägt die Anmeldung fehl.

`cterm ssh list` zeigt aktive Ziele, gespeicherte Aliase, Schlüsselzuordnungen und den Schlüssel für die nächste Anmeldung. [SSH-Anmeldung und Hostprüfung](docs/getting-started/ssh-terminal.md)

## Dateiübertragung

### Serielle Verbindung · SER-1

Öffnen Sie im gemeinsamen seriellen Terminal mit `Ctrl+] f` das Übertragungsmenü oder führen Sie die Befehle in einem zweiten Fenster aus.

```bash
cterm file send firmware.bin --session SER-1
cterm file receive /tmp/log.txt ./log.txt --session SER-1
```

Übertragungen benötigen eine wartende Linux-Shell und die im [Dateitransfer-Workflow](docs/getting-started/file-transfer.md) genannten Programme. Sie prüfen SHA-256 und wählen einen neuen Namen, statt ein vorhandenes Ziel zu überschreiben. Während einer Übertragung fragt `Ctrl+C` in einem gemeinsamen Attachment nach einer Abbruchbestätigung; andere Schreibzugriffe bleiben bis zur Bereinigung und Lease-Freigabe gesperrt.

### SFTP / SCP

```bash
cterm sftp user@192.0.2.8 put ./firmware.bin /tmp/firmware.bin
cterm scp user@192.0.2.8 get /tmp/log.txt ./log.txt
```

Diese Befehle verwenden dieselbe Schlüssel-/Passwortauthentifizierung und Hostprüfung wie SSH,
jedoch eine von Terminal-Sessions unabhängige Verbindung. Das Ersetzen vorhandener Dateien erfordert
`--overwrite`. Verzeichnisregeln, Abbruch und Grenzen beschreibt die
[Dateiübertragung](docs/getting-started/file-transfer.md#sftp-and-scp-over-ssh).

## Remote-Debugging mit GDB

Wählen Sie, wie der Debugger Ihr Linux-Programm erreicht. Jeder Weg benötigt zielkompatible Werkzeuge und passende Symbole.

| Weg | GDB-Verbindung | Konsole / Session während des Debuggings |
| --- | --- | --- |
| [Serielle Brücke](#serielle-gdb-brücke-windows--wsl2) | Workstation-GDB → ChannelTerm → Board-Seriell; Windows/WSL2-Beispiel unten | Bis zur Wiederherstellung für GDB reserviert |
| [Serielle Konsole + TCP](#gemeinsame-serielle-konsole--gdb-über-ethernet) | Workstation-GDB → Board-Netzwerk; WSL2, Linux, Windows oder macOS mit kompatiblem GDB | Für unabhängige Shell-/Log-Arbeit verfügbar |
| [Verwaltetes GDB/MI](docs/getting-started/gdb-debugging.md#managed-native-linux-prerequisites) | MCP steuert GDB; Host, Shell, Werkzeuge und ELF in einer nativen Linux-Umgebung | Ausgewählte Session während des Debuggings reserviert |

### Serielle GDB-Brücke: Windows + WSL2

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

[Serielle Brücke vorbereiten](docs/getting-started/gdb-debugging.md#prepare-and-open) · [GDB aus WSL2 verbinden](docs/getting-started/gdb-debugging.md#connect-independent-gdb-from-wsl2)

Bei dieser seriellen Brücke kann die KI tatsächliche Befehle und Beobachtungen mit `debug_bridge_report` im angehängten Terminal melden. Die Einträge sind als KI-Berichte gekennzeichnet, nicht als vollständiges automatisches GDB-Protokoll.

### Gemeinsame serielle Konsole + GDB über Ethernet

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

[Über TCP verbinden](docs/getting-started/gdb-debugging.md#shared-serial-console-with-tcp-gdb)

Dieser TCP-Weg verbindet sich direkt mit gdbserver, ohne `rsp-client` oder `debug_bridge_*`. Mensch und KI sehen die gemeinsame serielle Aktivität; externe GDB-Befehle und Ergebnisse bleiben in der Debugger-Ausgabe und werden nicht automatisch ins serielle Terminal gespiegelt.

## Funktionsweise

Verweise wie `SER-1` gelten nur für den jeweiligen Host. Wird er beendet, schließen sich seine Sessions. [Architekturübersicht](docs/architecture/overview.md)

Leser haben unabhängige Cursor. Rohe Schreibzugriffe werden serialisiert, koordinieren aber nicht die Bedeutung von Shell-Befehlen. Application-Leases sperren andere Schreiber vorübergehend während Befehlsausführung, Übertragungen und Debugging. Siehe [gemeinsame Sessions](docs/getting-started/shared-session.md) für Besitz und Nebenläufigkeit.

## Konfiguration

`config.toml` enthält serielle Profile, Verbindungsrichtlinien, SSH-Aliase und Schlüsselzuordnungen. Beim Speichern einer Verbindung merkt sich ChannelTerm die [Zeichenkodierung des Fensters](docs/reference/configuration.md#connection-aliases) pro Alias, getrennt für serielle Verbindungen und SSH. SSH-Passwörter werden nicht in die Konfigurationsdatei geschrieben.

Das Beispiel wählt einen verwalteten Schlüssel nach Benutzer, Host und Port. Die Zuordnung enthält nur den Schlüsselnamen.

```toml
[ssh.bindings]
"root@board.example:2222" = "vendor_key"
```

`state.json` speichert die Geräteidentität. Halten Sie `http-auth-token` geheim. [Serielle Profile](docs/getting-started/serial-profiles.md) · [Konfiguration und Pfade](docs/reference/configuration.md)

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
