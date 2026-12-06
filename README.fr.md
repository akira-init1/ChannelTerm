[English](README.md) | [Deutsch](README.de.md) | [Español](README.es.md) | [Français](README.fr.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | [Русский](README.ru.md) | [简体中文](README.zh-CN.md) | [繁體中文](README.zh-TW.md)

# ChannelTerm

**Des terminaux série et SSH pour le travail quotidien et le débogage de périphériques**

Utilisez l’interface graphique ou la ligne de commande sous Windows, Linux ou macOS sans client IA. Via MCP, un agent autorisé peut lire un terminal ou effectuer des transferts de fichiers SSH indépendants sans intervention humaine. Vous pouvez suivre la sortie du périphérique et reprendre la main sur le terminal partagé. Chaque agent peut disposer de ses propres identifiants et autorisations révocables séparément.

Enregistrez un port série ou une destination SSH sous un nom et choisissez quels agents peuvent le voir avec leurs identifiants actuels. Une fois que le Host a vérifié l’association, l’agent peut utiliser ce nom pour lire la sortie du terminal, envoyer des données au terminal ou transférer des fichiers. Chaque opération nécessite sa propre autorisation. Les connexions sont manuelles par défaut. Un administrateur peut autoriser un Agent à demander une connexion SSH avec une clé de serveur vérifiée pendant l’exécution du Host ou après le redémarrage du Host désigné. L’administrateur peut autoriser séparément les opérations de terminal et les transferts par protocole et par sens pour que l’Agent lance de nouvelles tâches après le redémarrage. Les tâches de l’appareil ne sont jamais rejouées. Dans les Channels enregistrés, un administrateur peut consulter les droits effectifs de chaque Agent et révoquer ensemble les autorisations temporaires et persistantes d’une opération. La commande `channelterm grants` permet aussi de le faire sans GUI. [Gérer les canaux enregistrés](docs/reference/cli.md#saved-channels).

Avec GDB, l’IA peut poser des points d’arrêt, parcourir un programme Linux et examiner ses variables. Connectez le port série sous Windows et lancez GDB dans WSL2, ou gardez la console partagée pendant que GDB utilise Ethernet. Pour ouvrir un pont GDB externe, l'agent doit disposer du droit `rsp` sur la connexion série enregistrée. [Choisir une configuration](#gdb-debugging).

> Ce document est la page d’entrée en français. Le [README anglais](README.md), le code source
> actuel et `channelterm --help` font autorité pour le comportement, les options et la compatibilité.

Pour les courtes fenêtres de démarrage, le Host peut interrompre U-Boot et vérifier l’invite. Exportez un ZIP de diagnostic, avec les octets bruts en option, pour analyser les échecs. Les agents doivent disposer du droit `uboot` sur la connexion série enregistrée. [Procédure U-Boot et diagnostic](docs/getting-started/serial-terminal.md#enter-u-boot-and-export-evidence).

Toutes les Sessions utilisent désormais un contrôle des opérations authentifié. Les clients CLI/Electron actuels s’adaptent automatiquement ; les anciens clients en écriture et stdio non enregistré doivent migrer. La reprise en main bloque les opérations de terminal en conflit avant la restauration. Les entrées de l’agent sur ce terminal restent suspendues jusqu’à une autorisation explicite. Les transferts de fichiers SSH autorisés séparément peuvent continuer ou démarrer pendant la reprise en main. Une restauration non confirmée peut fermer la Session ; les entrées interrompues ne sont jamais rejouées. Voir le [guide de migration](docs/getting-started/http-authentication-migration.md#default-controlled-sessions).

Dans Electron, le blocage de l’accès de l’IA protège une connexion enregistrée même après reconnexion. Après une reprise en main temporaire, l’agent peut attendre une autorisation explicite pendant trois minutes par défaut. Voir le [répertoire des terminaux et leurs commandes](docs/reference/gui-menus.md#terminal-directory-and-naming).

Depuis l’accueil Electron, ouvrez **Intégration de l’IA** pour enregistrer le Host connecté dans Codex, Claude Code ou Pi. OpenCode se configure manuellement. Les nouveaux agents doivent obtenir une autorisation explicite pour lire un terminal. Par défaut, les écritures sont désactivées. Sous **Identités des agents**, ouvrez **Autorisations des agents** pour autoriser les opérations sur les appareils de cet hôte. [Connecter un agent](docs/reference/gui-menus.md#ai-integration).

## Pourquoi ChannelTerm ?

Gardez votre terminal ouvert pendant que l’IA utilise la même connexion à l’appareil :

```text
                         +---- Human terminal
                         |
Serial device ---- Session
                         |
                         +---- AI / MCP client
```

Chaque observateur a son propre curseur de lecture. La ligne de commande affiche un aperçu des nouvelles entrées de l’agent. Electron affiche la sortie du périphérique ainsi que la source et le nombre d’octets écrits dans le panneau d’activité. [Visibilité du débogueur externe](#gdb-debugging).

## Ce que permet ChannelTerm

- **Partager la console :** humains et IA/MCP utilisent une Session série ou SSH.
- **Suivre le travail :** Suivez les entrées de l’agent et la sortie du périphérique dans la CLI connectée.
- **Déboguer Linux :** avec GDB géré, un pont série ou GDB par le réseau.
- **Transférer des fichiers :** sur la Session série partagée avec SHA-256, ou par des connexions SFTP/SCP dédiées.
- **Démarrer avec un attach :** `channelterm attach` peut créer automatiquement le Host local partagé.

## Installation

Téléchargez depuis [Releases](https://github.com/akira-init1/ChannelTerm/releases) l’archive adaptée
à votre système et à votre architecture, puis vérifiez-la avec le fichier `SHA256SUMS` de la même
version. Décompressez-la et exécutez `.\channelterm.exe install` sous Windows ou
`./channelterm install` sous Linux/macOS depuis le répertoire extrait. Les binaires précompilés
ne nécessitent pas Go.

La compilation depuis les sources nécessite Go 1.26 ou une version ultérieure. Utilisez une version
corrigée encore prise en charge, puis compilez depuis la racine du dépôt :

```bash
git clone https://github.com/akira-init1/ChannelTerm.git
cd ChannelTerm
go build ./cmd/channelterm
./channelterm install
```

`install` copie le binaire en cours d’exécution dans l’emplacement standard du programme pour
l’utilisateur courant, crée les commandes `channelterm` et `cterm`, ajoute leur répertoire au PATH
utilisateur seulement si nécessaire et initialise une configuration minimale absente. Ouvrez un
nouveau terminal si le PATH a changé. `channelterm uninstall` retire les commandes et la modification
du PATH appartenant à l’installateur, tout en conservant les données utilisateur.
`channelterm uninstall --purge` exige une confirmation explicite avant de supprimer la configuration,
l’état des périphériques et l’identifiant HTTP local.

L’installation affiche la version installée et la version cible et conserve les définitions d’agents modifiées. Utilisez `cterm registry list` pour les consulter ou `cterm registry add my-agent` pour créer un brouillon personnalisé. [Registre des agents](docs/reference/cli.md#agent-registry).

Les cibles de bureau prises en charge sont Windows, Linux et macOS sur amd64/arm64. Consultez
[Compiler et installer depuis les sources](docs/getting-started/build.md), le contrat complet
[`install` / `uninstall`](docs/reference/cli.md#install-and-uninstall), les
[emplacements de configuration](docs/reference/configuration.md) et le guide
[Compilation et tests](docs/development/building-and-testing.md).

La version candidate non signée a été validée pour un usage encadré sous Windows amd64 et Linux amd64 (WSL2). [Périmètre de validation par plateforme et vérifications restantes](docs/development/building-and-testing.md#release-candidate-validation-at-7b30bbc).

## Démarrage rapide : une commande, un terminal

Listez les périphériques série détectés, les Profile enregistrés et, lorsque le Host HTTP par défaut
est disponible, ses Sessions :

```bash
channelterm list
```

Le Host n’a pas besoin d’être actif. S’il est inaccessible, `list` signale MCP comme offline tout en
continuant d’afficher les périphériques et Profile locaux.

Consultez la [référence CLI](docs/reference/cli.md#list) pour le contrat complet des options.

Configuration facultative d’un agent. Pour travailler sans IA, passez directement à la commande de votre plateforme. Choisissez HTTP pour inscrire un agent installé avec sa propre identité. Définissez la variable d’environnement indiquée à partir du fichier privé de jeton, puis rechargez l’agent. Pour une configuration manuelle ou distante, utilisez `channelterm agent add`. L’écriture exige une autorisation explicite. [MCP](docs/getting-started/http-authentication-migration.md).

À chaque démarrage, la Master Valve du Host est fermée. L’opérateur utilise `channelterm valve open` pour permettre les accès IA déjà autorisés et `channelterm valve close` pour les bloquer.

```bash
channelterm init --mcp
```

Choisissez la case de l’Agent et du transport souhaités (par exemple `1a` pour HTTP sur la première ligne). La confirmation configure uniquement cet Agent. Même si aucun Agent ne figure dans le PATH, `L` affiche la liste complète et `M` les instructions de configuration manuelle.

Exécutez ensuite uniquement la commande correspondant à votre plateforme :

```bash
# Windows
channelterm serial COM8 --baud 115200 --label board

# Linux
channelterm serial /dev/ttyUSB0 --baud 115200 --label board

# macOS
channelterm serial /dev/cu.usbserial-110 --baud 115200 --label board
```

Cette seule commande `serial` ouvre le périphérique série et connecte le terminal courant. Si aucun
Host compatible n’écoute sur le point de terminaison par défaut, elle démarre automatiquement un
Host de Session MCP HTTP local temporaire. Le message de démarrage indique la référence et l’ID de la Session :

```text
Shared Session created: SER-1 (0123456789abcdef0123456789abcdef)
```

Pour qu’un agent HTTP puisse lire la sortie de ce terminal temporaire, autorisez la lecture pour l’enregistrement en cours. Renouvelez cette autorisation après chaque reconnexion. Pour autoriser la saisie, activez aussi l’écriture pour cet agent et accordez-lui le droit d’écriture sur cet enregistrement. [Gérer les droits sur le terminal temporaire](docs/reference/cli.md#temporary-session-terminal-access).

Aucun terminal distinct n’est nécessaire pour le serveur MCP dans ce parcours rapide. Tant que
l’attachement reste ouvert, un client MCP HTTP configuré peut utiliser
`http://127.0.0.1:37099/mcp` et piloter la même Session `SER-1`. Le Host temporaire et toutes ses
Sessions s’arrêtent lorsque l’attachement qui l’a créé se termine.

`--label board` est un nom d’affichage facultatif, pas un identifiant. Les autres clients doivent
utiliser `SER-1` ou l’ID opaque complet de la Session.

### À la fermeture du dernier terminal

Avant de vous connecter, lancez un de ces Hosts dans un terminal séparé. Le tableau suppose la
configuration par défaut et une sortie normale du dernier terminal avec `Ctrl+] q Enter`, sans autre client
ni tâche utilisant la Session.

| Objectif | Commande du Host | Résultat |
| --- | --- | --- |
| Libérer le port série après utilisation | `channelterm mcp --transport http` | Le port est libéré immédiatement. Une Session SSH se ferme et son shell devient inaccessible. Le Host s’arrête après environ 30 secondes d’inactivité complète. |
| Garder uniquement le Host en écoute | `channelterm mcp --transport http --idle-exit-timeout 0s` | Le Host reste en écoute et libère immédiatement le port ou la Session SSH. La prochaine connexion SSH ouvre un nouveau shell. |
| Conserver le Host et les Sessions ouvertes | `channelterm mcp --transport http --idle-session-timeout 0s --idle-exit-timeout 0s` | Le port reste occupé. Vous pouvez retrouver le même shell SSH tant que le Host et la connexion SSH restent actifs. |

Dès que le Host affiche `MCP Streamable HTTP listening on http://127.0.0.1:37099/mcp`, il accepte les
clients et peut rester silencieux. Pour SSH, ouvrez le shell depuis un autre terminal avec
`channelterm ssh user@host.example --shared`. Pour retrouver un shell conservé, utilisez la référence
affichée à l’ouverture, par exemple `channelterm attach SSH-1`. Appuyez sur `Ctrl+C` dans le terminal
du Host pour fermer toutes ses Sessions.

### Utilisations courantes

| Objectif | Commande |
| --- | --- |
| Ouvrir une Session série partagée et démarrer automatiquement un Host temporaire | `channelterm serial COM8 --baud 115200` |
| Configurer un client IA pris en charge pour le Host HTTP partagé | `channelterm init --mcp` |
| Lister ou rejoindre une Session existante | `channelterm list --kind session`, puis `channelterm attach SER-1` |
| Ouvrir une connexion série privée sans partage MCP | `channelterm serial COM8 --private --baud 115200` |
| Observer les événements structurés d’une Session | `channelterm events SER-1` |
| Ouvrir le menu guidé de transfert dans l’attachement partagé courant | Appuyez sur `Ctrl+]`, puis sur `3 Enter` |
| Envoyer ou recevoir via une Session partagée | `channelterm file send firmware.bin --session SER-1` ou `channelterm file receive /tmp/log.txt ./log.txt --session SER-1` |

En usage normal du terminal, hors transfert de fichiers ou prise de contrôle par le débogueur :

```text
Ctrl+C      Envoyer 0x03 au terminal distant
Ctrl+] q Enter    Quitter ce CLI ; un Host temporaire détenu par cet attachement s’arrête aussi
Ctrl+] ? Enter    Afficher l’aide locale des séquences d’échappement
```

Dans `cterm serial list`, saisissez `1n=Bench` pour nommer le premier appareil. Vérifiez le point de connexion et confirmez pour enregistrer le profil et le Channel même si le Host est hors ligne. Les profils SSH utilisent le même champ de nom.

Consultez la [référence CLI](docs/reference/cli.md#attach) pour toutes les commandes locales et le [guide MCP](docs/getting-started/mcp-server.md) pour la configuration des clients et l’accès des agents aux Sessions ouvertes par l’opérateur.

Surveillez les appels des agents enregistrés avec `channelterm agent activity --watch` dans un terminal séparé ou via **Affichage > Activité des agents** dans l’application de bureau. Les deux interfaces consultent le même hôte. [Surveiller l’activité des agents](docs/getting-started/mcp-server.md#monitor-agent-activity).

Pour bénéficier d’un workflow guidé réutilisable, installez l’
[Agent Skill `cterm-serial-debug`](docs/getting-started/mcp-server.md#install-the-bundled-agent-skill)
inclus dans un client compatible avec Agent Skills. `channelterm init --mcp` configure les clients
MCP, mais n’installe pas le Skill.

Le Host HTTP exige des identifiants Bearer enregistrés et écoute uniquement sur l’interface de bouclage par défaut. Les clients CLI/Electron locaux utilisent un identifiant de gestion distinct ; les clients IA disposent d’identifiants indépendants et d’autorisations explicites d’écriture. Le Host peut aussi [écouter sur un réseau local de confiance](docs/getting-started/mcp-server.md#listen-on-a-lan). Les clients distants envoient leur propre identifiant dans `Authorization`. N’exposez pas ce point de terminaison sans TLS et contrôles d’accès réseau supplémentaires.

<a id="exemples-de-workflows"></a>
<a id="débogage-linux-embarqué"></a>
<a id="lia-agit-lutilisateur-observe"></a>
<a id="lutilisateur-intervient"></a>

## Un terminal partagé en pratique

Pour cet exemple, autorisez l’agent à écrire sur le Host et accordez-lui le droit `exec` sur le terminal dont vous avez vérifié l’enregistrement.

Sur le Host qui exécutera la commande, ouvrez la Master Valve, vérifiez la Channel Valve et autorisez `terminal.exec` pour cet Agent et cet enregistrement avec `channelterm collab start`. Tous les clients utilisant le même identifiant secret d’Agent partagent cette autorisation. Elle prend fin au redémarrage du Host. [Guide CLI](docs/reference/cli.md#approve-an-agent-on-a-terminal).

Cet exemple nécessite un client qui transmet les métadonnées de contrôle du terminal. Un client MCP standard qui envoie uniquement la cible et la commande ne peut pas encore exécuter `terminal_exec`.

Un CLI connecté affiche une commande de l’agent dans un bloc local d’activité `AI`. `terminal_exec` évite d’inscrire cette commande dans l’historique d’une invite Bash inactive. Les lignes suivantes restent la sortie brute du terminal de l’appareil, et l’utilisateur peut de nouveau saisir du texte une fois le court bail de commande libéré :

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

La sortie exacte dépend de l’appareil connecté. Le bloc `AI` est une présentation locale issue des événements structurés de Session ; il n’est inséré ni dans le flux d’octets de l’appareil ni dans la sortie de terminal stockée. Les touches brutes et les programmes interactifs utilisent toujours `terminal_write` et conservent le comportement habituel de l’historique de l’appareil.

## Shell SSH partagé

Connectez-vous avec une clé privée autorisée (une phrase secrète est demandée pour les clés chiffrées) ou saisissez votre mot de passe à la demande
(aucun des deux n'est enregistré). Pour un serveur inconnu, vérifiez l'empreinte affichée et saisissez `yes`
pour enregistrer sa clé publique dans `~/.ssh/known_hosts` ; les clés modifiées sont refusées.
Ces invites nécessitent un terminal interactif :

```bash
# Terminal 1 : ouvrir le shell, puis y exécuter uname -a.
channelterm ssh user@192.168.1.50

# Terminal 2 : observer et utiliser le même shell.
channelterm attach SSH-1

# Dans un troisième terminal, ouvrez une autre connexion SSH sur le même Host.
channelterm ssh user@192.168.1.51 --shared
```

Gardez la première commande ouverte : sa fermeture arrête ce Host et ses Sessions. Le port local par défaut doit être libre ; utilisez `--listen` et le point de connexion attach affiché pour un autre Host. Le [guide SSH](docs/getting-started/ssh-terminal.md) décrit les chemins des clés, la vérification du serveur, les ports et les limites actuelles.

## Fichiers via SSH

Utilisez SFTP pour transférer et gérer les fichiers distants, ou SCP classique avec les serveurs POSIX compatibles :

```bash
channelterm sftp user@192.168.1.50 ls /tmp
channelterm sftp user@192.168.1.50 put ./firmware.bin /tmp/firmware.bin
channelterm sftp user@192.168.1.50 get /tmp/log.txt ./log.txt
channelterm scp user@192.168.1.50 put ./release /tmp/release --recursive
```

L’interface Electron affiche la progression SFTP/SCP et permet l’annulation depuis les actions
d’envoi/réception d’une Session SSH ouverte. Pour reprendre un fichier SFTP unique, activez
l’option de reprise ou répétez la commande avec `--resume` ; le préfixe existant et le fichier
complet sont vérifiés. SCP et les répertoires ne permettent pas la reprise. Voir le
[parcours des fichiers SSH](docs/getting-started/file-transfer.md#electron-sftpscp-progress-and-resume).

Ces commandes réutilisent l'authentification par clé/mot de passe et la vérification des hôtes SSH,
sur une connexion indépendante des Sessions de terminal. Le remplacement de fichiers nécessite
`--overwrite`. Voir [transfert de fichiers](docs/getting-started/file-transfer.md#sftp-and-scp-over-ssh)
pour les règles des répertoires, l'annulation et les limites.

Les transferts via les Sessions de terminal partagées utilisent un petit protocole de shell Linux.
Les connexions SSH dédiées aux fichiers utilisent SFTP ou SCP classique.

<a id="ia-fichiers-et-commandes-locales"></a>

## Fichiers via une Session partagée

La même Session série partagée peut aussi transférer des fichiers ordinaires et des répertoires, sans client IA ni agent de transfert installé séparément sur la carte. Dans un `attach` partagé actif, appuyez sur `Ctrl+]`, puis sur `3 Enter`, pour ouvrir le menu guidé d’envoi/réception. Les répertoires utilisent tar standard et des blocs acquittés qui facilitent l’annulation. Les mêmes opérations sont disponibles en ligne de commande :

```bash
channelterm file send firmware.bin --session SER-1
channelterm file receive /tmp/log.txt ./log.txt --session SER-1
channelterm file send ./build/release /tmp/release --session SER-1
channelterm file receive /var/log/myapp ./myapp --session SER-1
```

Les transferts nécessitent un shell Linux inactif et les outils indiqués dans le [guide de transfert](docs/getting-started/file-transfer.md). Ils vérifient SHA-256 et choisissent un nouveau nom au lieu d’écraser une destination existante. Pendant un transfert, `Ctrl+C` dans un attachement partagé demande confirmation de l’annulation ; les autres écritures restent bloquées jusqu’à la fin du nettoyage et à la libération du bail.

Les transferts de fichiers GUI et CLI utilisent Base64 par défaut et nécessitent `base64` et `tr` sur le périphérique.
Utilisez `--wire raw` uniquement sur des liaisons compatibles 8 bits sans XON/XOFF ; le contenu du fichier reste inchangé.

La reprise facultative prend en charge les fichiers et dossiers dans les deux sens, même après un redémarrage de la GUI ou du Host. Activez le point de reprise dans la GUI ou utilisez `--resumable`, puis `file resume JOB_ID --session SESSION`. Consultez le [guide de reprise](docs/getting-started/file-transfer.md#manual-resume-for-serial-files-and-directories) pour les instantanés, la vérification et la publication incertaine.

Les clients IA peuvent utiliser l'outil MCP unique `file_transfer` pour transférer des fichiers du
Host, plusieurs sélections, des répertoires et des archives TAR/gzip facultatives par liaison série
ou SSH. Configurez un répertoire de transfert dédié sur le Host et autorisez la cible, le protocole et le sens du transfert pour ce client. Consultez le
[guide de transfert](docs/getting-started/file-transfer.md#managed-mcp-transfers).
Une autorisation propre à la Session permet à un agent de réutiliser la connexion SSH pour SCP ou SFTP sans recevoir les identifiants.

<a id="gdb-debugging"></a>

## Débogage distant avec GDB

Choisissez comment le débogueur atteint votre programme Linux. Chaque voie nécessite des outils compatibles avec la cible et les symboles correspondants.

| Voie | Connexion GDB | Console / Session pendant le débogage |
| --- | --- | --- |
| [Pont série](#gdb-serial-bridge) | GDB du poste → ChannelTerm → port série de la carte ; exemple Windows + WSL2 ci-dessous | Réservée à GDB jusqu’à restauration |
| [Console série + TCP](#gdb-serial-tcp) | GDB du poste → réseau de la carte ; WSL2, Linux, Windows ou macOS avec GDB compatible | Disponible pour le shell et les journaux indépendants |
| [GDB/MI géré](docs/getting-started/gdb-debugging.md#managed-native-linux-prerequisites) | MCP contrôle GDB ; Host, shell, outils et ELF dans un même Linux natif. Opérateur local ou administrateur humain sans délégation. Le Host et le shell fonctionnent sans privilèges root. Les autorisations par cible pour les agents sont indisponibles. | Session choisie réservée pendant le débogage |

<a id="gdb-serial-bridge"></a>

### Pont GDB série : Windows + WSL2

**Windows connecte le port série ; WSL2 exécute GDB ; l’IA coordonne le débogage distant.** Le Host ChannelTerm Windows garde le port COM et la Session partagée ouverts. Un GDB compatible avec la cible dans WSL2 se connecte au gdbserver Linux de la carte via l’auxiliaire Linux `channelterm rsp-client` et le pont TLS/TCP authentifié.

**Contrôle et observation**

```mermaid
flowchart TB
    AI["Client IA"]
    Human["Terminal humain"]
    Host["Windows<br/>ChannelTerm Host"]
    GDB["WSL2 / Linux<br/>GDB compatible<br/>avec la cible"]
    AI -->|"MCP :<br/>préparer et gérer"| Host
    AI -->|"Outil de processus :<br/>commandes GDB"| GDB
    Human ---|"attach / rapports IA"| Host
```

**Chemin des données RSP**

```mermaid
flowchart TB
    GDB["WSL2 / Linux<br/>GDB compatible<br/>avec la cible"]
    Helper["Linux channelterm<br/>rsp-client"]
    Host["Windows ChannelTerm Host<br/>Port COM"]
    Board["Carte Linux<br/>gdbserver"]
    GDB <--> Helper
    Helper <-->|"TLS/TCP"| Host
    Host <-->|"RSP série"| Board
```

Conservez le pilote série Windows et la chaîne Linux : le périphérique série reste sous Windows et la carte n’a pas besoin de port GDB réseau.

1. Sous Windows, configurez le client IA avec `channelterm init --mcp` (HTTP), puis connectez la carte, par exemple avec `channelterm serial COM8 --baud 115200`. Utilisez ses paramètres série confirmés et laissez tourner le Host propriétaire.
2. Suivez les [étapes de préparation](docs/getting-started/gdb-debugging.md#prepare-and-open) : sauvegardez l’état TTY, préparez un `gdbserver --once stdio` compatible sur la carte et appelez `debug_bridge_start` via MCP. L’IA a aussi besoin d’un outil d’exécution de processus pour lancer GDB dans WSL2.
3. Dans WSL2, utilisez ChannelTerm Linux, un GDB compatible et l’ELF correspondant. Enregistrez le descripteur privé dans `bridge.json` sur le système de fichiers WSL (`chmod 600`). Le [guide WSL2](docs/getting-started/gdb-debugging.md#connect-independent-gdb-from-wsl2) décrit réseau et chemins. Remplacez le chemin ci-dessous :

```text
(gdb) target remote | channelterm rsp-client --connection /home/EXAMPLE/private/bridge.json
(gdb) break main
(gdb) continue
(gdb) next
(gdb) backtrace
(gdb) detach
```

4. Sous Windows, `channelterm debug list` ou `channelterm debug list --json` affichent les ports et états des ponts. Après GDB detach, confirmez le retour de la carte au shell, puis appelez `debug_bridge_restore` avec l’état TTY sauvegardé pour reprendre l’usage du terminal partagé.

Pour ce pont série, l’IA peut publier ses commandes réelles et observations via `debug_bridge_report` dans le terminal attaché. Ces entrées sont étiquetées comme rapports IA, pas comme un enregistrement automatique complet de GDB.

<a id="gdb-serial-tcp"></a>

### Console série partagée + GDB par Ethernet

La console série reste disponible pour les journaux et le shell partagés pendant que GDB utilise le réseau. Host série et GDB peuvent être sur le même ordinateur ou sur des machines différentes ; pilotes et chaîne d’outils cible se choisissent indépendamment.

```mermaid
flowchart TB
    AI["Client IA"]
    Human["Terminal humain"]
    Host["ChannelTerm Host"]
    GDB["GDB du poste de travail<br/>WSL2 / Linux<br/>Windows / macOS"]
    subgraph Board["Carte Linux"]
        Console["Shell série / journaux"]
        Server["gdbserver"]
    end
    Human ---|"attach"| Host
    AI -->|"MCP"| Host
    AI -->|"Outil de processus : commandes GDB"| GDB
    Host <-->|"Série"| Console
    GDB <-->|"TCP / Ethernet"| Server
```

Faites tourner gdbserver indépendamment du shell série interactif si vous souhaitez continuer à y saisir des commandes. Chargez l’ELF correspondant dans GDB et connectez-vous sur un réseau restreint comme ci-dessous (remplacez `TARGET_IP` et le port). Le [guide console série + TCP](docs/getting-started/gdb-debugging.md#shared-serial-console-with-tcp-gdb) décrit le démarrage cible, les entrées/sorties et les tunnels SSH.

```text
(gdb) target remote TARGET_IP:2345
```

Cette voie TCP rejoint directement gdbserver, sans `rsp-client` ni `debug_bridge_*`. Humains et IA voient l’activité série partagée ; les commandes et résultats de GDB externe restent dans la sortie du débogueur et ne sont pas automatiquement recopiés dans le terminal série.

CI vérifie GDB/MI géré et le pont externe avec de vrais GDB/gdbserver sur des PTY Linux. La [procédure complète](docs/getting-started/gdb-debugging.md) décrit configuration, compatibilité, alternatives SSH et récupération.

## Fonctionnement

```text
Human CLI -----+
               +--> Session Host --> Session <--> Channel <--> Serial / SSH endpoint
AI via MCP ----+                         |
                                        +-- retained output, activity, events
                                        `-- serialized writes
```

Le Session Host possède les connexions et gère la durée de vie des Sessions. Un Serial ou SSH Transport établit un Channel indépendant du protocole ; la Session lit ce Channel, conserve en mémoire une quantité limitée de sortie, d’activité et d’événements, et sérialise les écritures. Les adaptateurs CLI et MCP réutilisent le même comportement du Core. La présentation, comme la coloration et le bloc d’activité `AI`, reste en dehors des données de terminal stockées.

Les lecteurs disposent de curseurs indépendants. Les écritures brutes sont sérialisées, sans coordination du sens des commandes shell. Les baux applicatifs bloquent temporairement les autres écritures pendant les commandes, transferts et débogages. Voir les [Sessions partagées](docs/getting-started/shared-session.md) pour la propriété et la concurrence.

Les références partagées comme `SER-1` ne sont valides que dans le processus Host qui les possède. Arrêter ce Host ferme ses Sessions. Une connexion CLI supplémentaire peut se terminer indépendamment, mais quitter la connexion propriétaire d’un Host temporaire ou la commande SSH propriétaire ferme aussi leurs Sessions. Voir la [vue d’ensemble de l’architecture](docs/architecture/overview.md) pour les limites entre couches.

## Configuration

`config.toml` contient les valeurs par défaut de l’utilisateur. Les profils série et SSH se trouvent dans `connections/serial.toml` et `connections/ssh.toml`, à côté du fichier de configuration sélectionné. `state.json` conserve les identités des périphériques. `http-host.json` sélectionne le registre des clients HTTP indépendants au moyen d’un ID public du Host. Les tokens clients sont secrets : ne les partagez pas et ne les ajoutez pas au dépôt.

```powershell
# Enregistrer et réutiliser un profil série.
channelterm serial COM8 --baud 115200 --save board
channelterm serial --profile board

# Utiliser un autre config.toml pour cette opération.
channelterm config --config ./channelterm.toml serial list
```

[profils série](docs/getting-started/serial-profiles.md) · [référence de configuration](docs/reference/configuration.md)

## Documentation

- [Index de la documentation](docs/README.md)
- [Prototype GUI Electron et développement](docs/development/electron-gui.md) — Le Host local par défaut est connecté ou démarré automatiquement ; créez des sessions série et SSH directement dans la GUI. Parcourez les dossiers de l’appareil et transférez fichiers et dossiers par liaison série dans les deux sens avec progression dans la GUI. Ouvrez plusieurs fenêtres et onglets de terminal, et déplacez un onglet vers une nouvelle fenêtre sans fermer sa session partagée. Réorganisez les onglets et affichez deux vues de terminal côte à côte ou superposées, avec des curseurs de sortie indépendants.

Ouvrez **AI Integration** pour enregistrer un agent, examiner sa configuration MCP ou confirmer une réparation pour l’identité sélectionnée. [Configuration et réparation](docs/getting-started/mcp-server.md#desktop-client-setup-and-repair).

Les [paquets de bureau](docs/development/electron-gui.md#local-desktop-packages) locaux non signés incluent Electron et les auxiliaires Host/CLI correspondants ; les utilisateurs ne nécessitent ni Node ni Go. Des vérifications ZIP et installateur par utilisateur sont disponibles pour Windows x64. Les autres cibles natives et les appareils réels restent à valider. La signature et la publication du bureau ne sont pas configurées.

Par défaut, les Hosts HTTP libèrent les Sessions inutilisées et s’arrêtent après une période d’inactivité. Les paramètres du Host permettent de garder MCP actif en arrière-plan. [politique d’inactivité et la migration](docs/reference/configuration.md#host-idle-policy)

- [Utiliser le terminal série](docs/getting-started/serial-terminal.md)
- [Utiliser un shell SSH](docs/getting-started/ssh-terminal.md)
- [Partager une Session](docs/getting-started/shared-session.md)
- [Workflow de transfert de fichiers](docs/getting-started/file-transfer.md)
- [Serveur MCP](docs/getting-started/mcp-server.md)
- [Procédure de débogage GDB](docs/getting-started/gdb-debugging.md)
- [Référence CLI](docs/reference/cli.md)
- [Référence des outils MCP](docs/reference/mcp-tools.md)
- [Identifiants et références](docs/reference/identifiers.md)
- [Vue d’ensemble de l’architecture](docs/architecture/overview.md)

Pour les options exactes et leurs valeurs par défaut, la sortie `--help` du programme en cours d’exécution fait autorité.

## Feuille de route

Les connexions série et les shells SSH PTY sont des Transports implémentés ; des clients de fichiers dédiés SFTP et SCP traditionnel sont également disponibles. SSH exec arbitraire et Telnet restent des orientations futures, et non des fonctionnalités implémentées ou des engagements de livraison.

ChannelTerm n’implémente actuellement ni JTAG/OpenOCD, ni périphériques série virtuels, ni IA intégrée, ni orchestration multi-agents.

## Licence

ChannelTerm est distribué sous [licence Apache 2.0](LICENSE).
