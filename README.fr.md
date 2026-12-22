[English](README.md) | [Deutsch](README.de.md) | [Español](README.es.md) | [Français](README.fr.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | [Русский](README.ru.md) | [简体中文](README.zh-CN.md) | [繁體中文](README.zh-TW.md)

# <img src="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/logo/channelterm-logo-12-channels.svg" width="44" height="44" align="absmiddle" alt=""> ChannelTerm

[![Release](https://img.shields.io/github/v/release/akira-init1/ChannelTerm)](https://github.com/akira-init1/ChannelTerm/releases/latest)
[![Go](https://img.shields.io/github/go-mod/go-version/akira-init1/ChannelTerm)](go.mod)
[![License](https://img.shields.io/github/license/akira-init1/ChannelTerm)](LICENSE)
[![CI](https://github.com/akira-init1/ChannelTerm/actions/workflows/ci.yml/badge.svg)](https://github.com/akira-init1/ChannelTerm/actions/workflows/ci.yml)

**Déboguez votre carte avec l’IA. Restez dans le même terminal.**

ChannelTerm vous permet de partager un vrai terminal série ou SSH avec votre client IA. Lisez la même sortie, suivez les commandes de terminal de l’IA et utilisez la carte à tour de rôle. Il fonctionne sous Windows, Linux et macOS et connecte les clients IA externes via MCP.

> Ce document est la page d’entrée en français. Le [README anglais](README.md), le code source
> actuel et `channelterm --help` font autorité pour le comportement, les options et la compatibilité.

[Démonstrations](#demos) · [Installation et désinstallation](#installation-et-désinstallation) · [Démarrage rapide](#démarrage-rapide) · [⭐ Configurer un client IA](#ai-client) · [Déboguer plusieurs cartes sur un seul Host](#déboguer-plusieurs-cartes-sur-un-seul-host) · [Isoler les sessions avec plusieurs Hosts](#isoler-les-sessions-avec-plusieurs-hosts) · [Transfert de fichiers](#transfert-de-fichiers) · [Débogage distant avec GDB](#débogage-distant-avec-gdb)

<a id="demos"></a>

## Partager un terminal avec l’IA

Ces deux démonstrations rejouent des données d’exemple dans des terminaux natifs. Le bloc `AI` indique les commandes de l’IA. Vous saisissez les vôtres à l’invite du shell.

### Du port série à SSH · Windows Terminal × Jetson Nano

1. Connectez-vous à `COM4`. L’IA vérifie l’architecture du processeur avec `uname -m`, puis vous exécutez `hostname`.
2. Appuyez sur `Ctrl+]` puis sur `q` pour quitter la session. Après le message `Detached.`, connectez-vous à la même carte en SSH depuis la même fenêtre PowerShell.
3. L’IA vérifie l’état de `eth0`, puis vous consultez son adresse IPv4. La barre du bas passe de `SER-1` à `SSH-1`.

<p align="center">
  <a href="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-windows-jetson-nano-serial-ssh.gif"><img src="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-windows-jetson-nano-serial-ssh.gif" width="720" alt="Du port série à SSH · Windows Terminal × Jetson Nano"></a>
</p>

### Diagnostic du pilote de la caméra · VS Code × i.MX 95

1. Envoyez le script de diagnostic `probe.sh` à la carte par le port série.
2. L’IA exécute le script et constate que la lecture de l’identifiant de la puce IMX219 a échoué. Le résultat `unbound` confirme qu’aucun pilote n’est associé au périphérique.
3. Téléchargez `probe.log`. Après chaque transfert, `MATCH` indique que les empreintes SHA-256 locale et distante sont identiques.

<p align="center">
  <a href="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-vscode-imx95-kernel.gif"><img src="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-vscode-imx95-kernel.gif" width="720" alt="Diagnostic du pilote de la caméra · VS Code × i.MX 95"></a>
</p>

<details>
<summary>Affichage des commandes de l’IA et historique du shell</summary>

La sortie dépend de l’appareil. La CLI génère le bloc local `AI` à partir des événements de la Session. Ce bloc ne figure ni dans le flux d’octets de l’appareil ni dans la sortie enregistrée du terminal.

Lorsque Bash attend une commande, `terminal_exec` évite d’inscrire la commande de l’IA dans l’historique du shell courant. Pour les frappes brutes et les programmes interactifs, `terminal_write` préserve le comportement habituel de l’appareil en matière d’écho et d’historique.

</details>

## Fonctionnalités principales

| Tâche | Options |
| --- | --- |
| [Débogage sous Linux](#débogage-distant-avec-gdb) | Utilisez GDB géré, un pont série ou GDB sur le réseau. |
| [Diagnostic du noyau](#ai-client) | Analysez les échecs de démarrage, les erreurs de pilotes et les plantages du noyau avec [`cterm-kernel-debug`](.agents/skills/cterm-kernel-debug/SKILL.md). |
| [Transfert de fichiers](#transfert-de-fichiers) | Vérifiez les transferts série avec SHA-256 ou utilisez des connexions SFTP/SCP dédiées. |
| [Plusieurs cartes](#isoler-les-sessions-avec-plusieurs-hosts) | Attribuez un Host MCP local à chaque carte et sélectionnez les appareils sur plusieurs Hosts avec un seul jeu de [Skills](#comment-lia-choisit-un-appareil). |

Pour les courtes fenêtres de démarrage, le Host peut interrompre U-Boot et vérifier l’invite. Exportez un ZIP de diagnostic, avec les octets bruts en option, pour analyser les échecs. [Procédure U-Boot et diagnostic](docs/getting-started/serial-terminal.md#enter-u-boot-and-export-evidence).

## Installation et désinstallation

### Plateformes prises en charge

| Système | Version minimale | Architecture |
| --- | --- | --- |
| Windows | 10 / Server 2016 | `amd64` · `arm64` |
| Linux | Noyau 3.2 | `amd64` |
| Linux | Noyau 3.7 | `arm64` |
| macOS | 12 Monterey | `amd64` (Intel) · `arm64` (Apple silicon) |

Les [versions minimales](docs/development/building-and-testing.md#minimum-host-os-versions) concernent l’ordinateur qui exécute ChannelTerm compilé avec Go 1.26.x. La carte peut utiliser un autre système d’exploitation.

### Téléchargement

Téléchargez l’archive adaptée à votre système depuis [Releases](https://github.com/akira-init1/ChannelTerm/releases/latest). Dans le nom du fichier, `<version>` exclut le `v` initial et `<arch>` vaut `amd64` ou `arm64`.

| Système | Archive |
| --- | --- |
| Windows | `channelterm_<version>_windows_<arch>.zip` |
| Linux | `channelterm_<version>_linux_<arch>.tar.gz` |
| macOS | `channelterm_<version>_macos_<arch>.tar.gz` |

Vérifiez l’archive avec le fichier `SHA256SUMS` de la même version, puis décompressez-la.

### Installation

Dans le dossier extrait, exécutez la commande correspondant à votre système. Inutile de renommer le fichier ou d’installer Go.

**Windows**

```powershell
.\channelterm.exe install
```

**Linux / macOS**

```bash
./channelterm install
```

Ouvrez un nouveau terminal et lancez `cterm version`. Les commandes `channelterm` et `cterm` (forme courte) sont disponibles pour votre compte.

[Compiler à partir des sources](docs/getting-started/build.md) · [Options d’installation](docs/reference/cli.md#install-and-uninstall)

### Désinstallation

Supprimez les commandes et l’entrée PATH ajoutées par le programme d’installation. Vos données sont conservées.

```bash
cterm uninstall
```

Pour supprimer aussi la configuration par défaut, l’état des appareils et le jeton HTTP local, exécutez la commande suivante et confirmez. Les fichiers de clés SSH et les inscriptions dans les clients IA sont conservés.

```bash
cterm uninstall --purge
```

## Démarrage rapide

Choisissez le port série ou SSH. Le Host local par défaut démarre si nécessaire lors de la connexion.

| Commande | Affichage dans le terminal |
| --- | --- |
| `cterm serial list` | Ports série détectés et profils enregistrés |
| `cterm ssh list` | Sessions SSH actives et cibles enregistrées |
| `cterm list` | Périphériques locaux, profils enregistrés et sessions actives |

### Port série

Choisissez une commande selon votre système et adaptez le port et le débit de la carte. Ces paramètres seront enregistrés sous le nom `imx6ull`.

| OS | Commande |
| --- | --- |
| Windows | `cterm serial COM8 --baud 115200 --save imx6ull` |
| Linux | `cterm serial /dev/ttyUSB0 --baud 115200 --save imx6ull` |
| macOS | `cterm serial /dev/cu.usbserial-110 --baud 115200 --save imx6ull` |

Appuyez sur `Ctrl+] q` pour détacher la fenêtre. Utilisez `cterm serial` pour afficher les ports détectés et les profils enregistrés, puis `cterm serial imx6ull` pour rejoindre la session ou vous reconnecter. Ajoutez `--private` pour ouvrir un port libre sans le partager.

```text
imx6ull  SER-1 | COM8 | 115200                  Ctrl+] Menu
```

### SSH

Adaptez le compte et l’adresse. SSH utilise le port `22` par défaut. Pour en changer, utilisez par exemple `-p 2222`. Vérifiez l’empreinte avant d’accepter une clé de serveur nouvelle ou modifiée. Saisissez les mots de passe uniquement dans le terminal.

```bash
cterm ssh root@192.0.2.8
```

Sur les terminaux compatibles, le texte défile au-dessus d’une barre fixe.

```text
SSH-1  root@192.0.2.8:22                        Ctrl+] Menu
```

Utilisez `--label imx6ull` pour afficher un nom avant la référence de session. Pour vous reconnecter avec un alias, appuyez sur `Ctrl+] s` et enregistrez la connexion SSH sous le nom `imx6ull`. La fois suivante, exécutez `cterm ssh imx6ull`.

Avec `cterm ssh root@192.0.2.8 --private`, vous ouvrez un shell privé auquel les autres clients ne peuvent pas se joindre.

### Quitter, conserver et rejoindre une session

Ouvrez le menu avec `Ctrl+]`, puis appuyez sur `q` pour quitter la session.

**Pour passer la main à un agent**, appuyez sur `Ctrl+]`, activez `Keep: On` avec `k`, puis appuyez sur `q`. Pour revenir, lancez `cterm list -i`, choisissez la session avec ↑↓ et appuyez sur Entrée. Dans la liste, `k` active ou désactive la conservation, `x` demande confirmation avant de fermer pour tous et `q` quitte la liste.

| Objectif | Commande |
| --- | --- |
| Voir pourquoi le Host reste actif | `cterm mcp status` ou `cterm mcp status --watch` |
| Vérifier les paramètres du prochain démarrage | `cterm mcp config show` |
| Conserver une session ou lever la protection | `cterm keep SER-1` ou `cterm unkeep SER-1` |
| Accorder 30 secondes pour revenir | `cterm mcp config set idle-timeout 30` |
| Délai d’inactivité des sessions ouvertes par l’agent sur tout Host lancé à la demande avant la connexion d’un terminal (300 secondes par défaut) | `cterm mcp config set agent-idle-timeout 300` |
| Toujours conserver les sessions détachées | `cterm mcp config set keep-detached true` |
| Rétablir la fermeture automatique après détachement (par défaut) | `cterm mcp config set keep-detached false` |
| Ramener le délai à 0 seconde (par défaut) | `cterm mcp config set idle-timeout 0` |

- **v0.5.0** Après le départ de la dernière fenêtre, le Host et la session restent actifs. Le port série reste occupé ou la connexion SSH reste ouverte.
- **v0.6.0** Par défaut, quitter la dernière fenêtre libère immédiatement le port ou coupe SSH. Le Host lancé à la demande s’arrête une fois vide. Si une tâche est en cours, `Ctrl+] q` propose de déconnecter avec `q`, de garder la session et quitter avec `k` ou d’annuler avec `Esc`. Fermer directement la fenêtre ignore cet avertissement et peut interrompre la tâche si Keep est désactivé.

`idle-timeout` fixe le délai en secondes dès que la session devient inactive. Avec `0` (par défaut), elle se ferme immédiatement. Avec `30`, vous avez 30 secondes pour la rejoindre. Les réglages s’appliquent au prochain Host. Les Hosts lancés manuellement, à la connexion ou au démarrage restent actifs.

[Gestion des sessions (`cterm list --interactive`)](docs/reference/cli.md#list) · [Réglages de fermeture](docs/reference/configuration.md#automatic-host-lifetime)

### Rejoindre une session depuis un autre terminal

Utilisez les références de `cterm list` ou copiez la commande affichée sous `Attach:`. Choisissez l’une des deux commandes ci-dessous.

```bash
cterm attach SER-1
cterm attach SSH-1
```

**Raccourcis hors transfert et débogage**

```text
Ctrl+C      Envoyer 0x03 au terminal distant
Ctrl+]      Ouvrir le menu du terminal
Ctrl+] b    Appliquer le débit série dès confirmation sans l’enregistrer
Ctrl+] e    Choisir l’encodage du texte de cette fenêtre
Ctrl+] n    Modifier uniquement l’alias de la session en cours
Ctrl+] s    Vérifier et enregistrer la connexion dans config.toml
Ctrl+] k    Basculer la conservation temporaire
Ctrl+] x    Confirmer la fermeture pour tous
Ctrl+] q    Détacher cette fenêtre
Ctrl+] ?    Afficher l’aide locale des séquences d’échappement
```

Si la connexion n’a pas d’alias, appuyez sur `Ctrl+] s`, saisissez `imx6ull` à l’invite `Alias>` et appuyez sur Entrée pour vérifier les paramètres. Appuyez à nouveau sur Entrée pour enregistrer ou sur Échap pour annuler. `Modified` indique que les paramètres actuels diffèrent du profil enregistré. Vérifiez les changements et appuyez sur `y` pour mettre à jour le profil. [Exemple du menu série](docs/getting-started/serial-terminal.md#save-a-connection-from-the-menu)

Pour mettre à jour un profil ou changer la vitesse d’un port partagé, appuyez sur `y` pour confirmer ou sur Échap pour annuler. Entrée laisse l’aperçu ouvert. `Unavailable` indique que le profil n’a pas pu être vérifié.

### Host en arrière-plan et démarrage automatique

| Mode | Quand le choisir | Lancement |
| --- | --- | --- |
| À la demande (par défaut) | Débogage occasionnel avec arrêt automatique en cas d’inactivité | Connexion série ou SSH |
| En arrière-plan | Un agent peut se connecter même après la fermeture du terminal | Si le Host est arrêté, lancez `cterm mcp start` |
| À la connexion | Démarrage à chaque ouverture de session | `cterm mcp autostart enable` |
| Au démarrage du système | Fonctionnement autonome sans ouvrir de session | `cterm mcp autostart enable --boot` |

Utilisez `cterm mcp status` pour vérifier l’état du Host et `cterm mcp stop` pour l’arrêter avec toutes ses sessions.

Exécutez `cterm install` puis choisissez un mode de démarrage automatique. Remplacez `enable` par `status` pour vérifier le réglage ou par `disable` pour le désactiver. [Le démarrage avec le système nécessite des droits d’administration](docs/reference/cli.md#host-autostart).

<a id="ai-client"></a>

## ⭐ Configurer un client IA

```bash
cterm init --mcp
```

Appuyez sur Entrée pour choisir HTTP, puis rechargez les clients détectés (Codex, Claude Code, OpenCode ou Zoo Code). Gardez la configuration générée confidentielle. L’inscription ne démarre aucun Host et n’installe aucun Skill.

Choisissez `3` pour utiliser stdio partagé. Si le Host est hors ligne, demandez à l’agent d’appeler `host_start` et autorisez ce démarrage dans le client. Si le client ne prend pas en charge la confirmation, exécutez `cterm mcp start` en local.

[Installez les Skills nécessaires](docs/getting-started/mcp-server.md#install-the-bundled-agent-skill) une seule fois par client, même pour plusieurs Hosts.

| Skill | Tâche |
| --- | --- |
| [`cterm-serial-debug`](.agents/skills/cterm-serial-debug/SKILL.md) | Diagnostiquer une console série partagée |
| [`cterm-ssh-debug`](.agents/skills/cterm-ssh-debug/SKILL.md) | Trouver une cible SSH et ouvrir ou réutiliser son shell |
| [`cterm-file-transfer`](.agents/skills/cterm-file-transfer/SKILL.md) | Transférer et vérifier des fichiers en ligne de commande |
| [`cterm-gdb-debug`](.agents/skills/cterm-gdb-debug/SKILL.md) | Choisir une configuration GDB et déboguer un programme Linux |
| [`cterm-kernel-debug`](.agents/skills/cterm-kernel-debug/SKILL.md) | Diagnostiquer les problèmes de démarrage, de pilotes et les plantages du noyau Linux |

Le Host HTTP écoute par défaut sur `127.0.0.1:37099` et exige un jeton. Protégez les [connexions réseau](docs/getting-started/mcp-server.md#listen-on-a-lan) avec TLS et des restrictions d’accès.

Si le client affiche [HTTP 401 Unauthorized](docs/getting-started/mcp-server.md#troubleshoot-http-401), vérifiez l’adresse MCP sélectionnée et le jeton Bearer.

## Déboguer plusieurs cartes sur un seul Host

Un seul Host gère cinq sessions indépendantes sur quatre appareils. Vous pouvez partager `SSH-1` avec l’IA tout en gardant ouverte la console série (`SER-1`) de l’appareil A.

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

Chaque client lit indépendamment : l’IA ne consomme pas la sortie que vous observez. ChannelTerm affiche les écritures de terminal de l’IA ; les débogueurs externes ont leurs propres [règles de visibilité](#débogage-distant-avec-gdb).

## Isoler les sessions avec plusieurs Hosts

Un seul Host suffit pour déboguer plusieurs cartes à la fois. Pour séparer les sessions par projet, démarrez un Host MCP local sur un port différent pour chaque projet. Les Hosts peuvent partager la configuration et les identifiants. Utiliser des ports différents ne suffit pas à limiter les accès.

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

Gardez la carte A sur le Host par défaut du port `37099`. Pour la carte B, exécutez chaque ligne dans un terminal distinct. Laissez la première commande en cours d’exécution et remplacez `COM9` et `board-b.example` par le port et l’adresse de la carte B.

```bash
cterm mcp --transport http --listen 127.0.0.1:37999
cterm serial COM9 --baud 1500000 --save rk3588 --endpoint 37999
cterm ssh root@board-b.example -p 22 --endpoint 37999
cterm list --endpoint 37999
```

`--listen` démarre le Host de B. `--endpoint 37999` sélectionne `http://127.0.0.1:37999/mcp`. `-p` indique le port SSH de la carte.

Si A est déjà enregistré sous `channelterm`, ajoutez seulement B en HTTP et rechargez le client. [Inscriptions nommées](docs/getting-started/mcp-server.md#register-more-than-one-local-host)

```bash
cterm init --mcp --name rk3588 --endpoint 37999
```

### Comment l’IA choisit un appareil

Les Skills demandent à l’IA de vérifier l’appareil et le type de connexion avant de lire la sortie. Un nom d’inscription ou un alias enregistré ne suffit pas à identifier une session active.

| Demande ou événement | Comportement attendu |
| --- | --- |
| Lire la console série de `rk3588` | Vérifier que l’alias correspond à `COM9` et lire uniquement la session confirmée sur B. |
| Lire `SER-1` | Demander quel Host utiliser avant toute lecture. |
| Demander SSH avec le seul alias série | Demander la destination SSH sans toucher aux autres shells. |
| Le Host B est hors ligne | S’arrêter et vérifier de nouveau B à son retour. Ne pas basculer sur A. |

### Fermer une session ou arrêter un Host

Vérifiez les numéros avec `list`. Si les deux Hosts ont une session `SER-1`, affichez les choix avec la première commande et annulez avec `q`. La seconde ferme uniquement la session série de B pour tous.

```bash
cterm close SER-1
cterm close SER-1 --endpoint 37999
```

```text
1  http://127.0.0.1:37099/mcp  SER-1  COM8  imx6ull  115200
2  http://127.0.0.1:37999/mcp  SER-1  COM9  rk3588  1500000
Select a session to close [1-2, q to cancel]
```

Dans `cterm mcp --stop`, choisissez `127.0.0.1:37999`, vérifiez les sessions restantes et confirmez. Vous pouvez aussi utiliser directement `cterm mcp --stop --endpoint 37999`. A reste actif.

Seuls les Hosts locaux administrables sont détectés. Les sessions, numéros et historiques sont distincts. Un même compte peut partager jetons, clés et configuration. Des ports différents ne limitent pas les droits d’accès au matériel. [Gestion des Hosts locaux](docs/reference/cli.md#local-host-management)

## Clés SSH

### Clé par défaut

Exécutez `cterm setup key` pour créer la clé de connexion à la carte et afficher sa clé publique. Ajoutez-la une fois au fichier `~/.ssh/authorized_keys` du compte sur la carte pour l’utiliser avec SSH, SFTP, SCP et MCP. Relancez la commande pour retrouver la même clé publique.

ChannelTerm conserve les fichiers de clés dans `ssh/identities/` sous le [répertoire de configuration](docs/reference/configuration.md#paths). Sous Windows, le chemin est `%APPDATA%\channelterm\ssh\identities\`.

La clé privée par défaut se nomme `ChannelTerm_ed25519` et la clé publique `ChannelTerm_ed25519.pub`. Aucune entrée dans `config.toml` n’est nécessaire. Copiez uniquement la clé publique sur la carte.

### Importer une clé existante (facultatif)

Si la carte accepte déjà une autre clé, remplacez le chemin Windows et `board.example` dans cet exemple. `--import` copie la clé sous le nom `vendor_key` dans `ssh/identities/` et conserve le fichier d’origine. Pour ce compte, cet hôte et ce port, `cterm ssh key bind` inscrit uniquement le nom de la clé dans `config.toml`.

```powershell
cterm setup key --name vendor_key --import "D:\keys\vendor_ed25519"
cterm ssh key bind vendor_key root@board.example -p 2222
```

### Choix de la clé à la connexion

L’option `-i PATH` est prioritaire sur une association correspondante. En l’absence des deux, ChannelTerm utilise la clé par défaut. Si elle est absente, le terminal local peut demander un mot de passe si le serveur le permet. Si une clé associée est introuvable, la connexion échoue.

`cterm ssh list` affiche les cibles actives, les alias enregistrés, les associations de clés et la clé de la prochaine connexion. [Connexion SSH et vérification du serveur](docs/getting-started/ssh-terminal.md)

## Transfert de fichiers

### Port série · SER-1

Dans le terminal série partagé, ouvrez le menu de transfert avec `Ctrl+] f` ou exécutez les commandes dans une autre fenêtre.

```bash
cterm file send firmware.bin --session SER-1
cterm file receive /tmp/log.txt ./log.txt --session SER-1
```

Les transferts nécessitent un shell Linux inactif et les outils indiqués dans le [guide de transfert](docs/getting-started/file-transfer.md). Ils vérifient SHA-256 et choisissent un nouveau nom au lieu d’écraser une destination existante. Pendant un transfert, `Ctrl+C` dans un attachement partagé demande confirmation de l’annulation ; les autres écritures restent bloquées jusqu’à la fin du nettoyage et à la libération du bail.

### SFTP / SCP

```bash
cterm sftp user@192.0.2.8 put ./firmware.bin /tmp/firmware.bin
cterm scp user@192.0.2.8 get /tmp/log.txt ./log.txt
```

Ces commandes réutilisent l'authentification par clé/mot de passe et la vérification des hôtes SSH,
sur une connexion indépendante des Sessions de terminal. Le remplacement de fichiers nécessite
`--overwrite`. Voir [transfert de fichiers](docs/getting-started/file-transfer.md#sftp-and-scp-over-ssh)
pour les règles des répertoires, l'annulation et les limites.

## Débogage distant avec GDB

Choisissez comment le débogueur atteint votre programme Linux. Chaque voie nécessite des outils compatibles avec la cible et les symboles correspondants.

| Voie | Connexion GDB | Console / Session pendant le débogage |
| --- | --- | --- |
| [Pont série](#pont-gdb-série--windows--wsl2) | GDB du poste → ChannelTerm → port série de la carte ; exemple Windows + WSL2 ci-dessous | Réservée à GDB jusqu’à restauration |
| [Console série + TCP](#console-série-partagée--gdb-par-ethernet) | GDB du poste → réseau de la carte ; WSL2, Linux, Windows ou macOS avec GDB compatible | Disponible pour le shell et les journaux indépendants |
| [GDB/MI géré](docs/getting-started/gdb-debugging.md#managed-native-linux-prerequisites) | MCP contrôle GDB ; Host, shell, outils et ELF dans un même Linux natif | Session choisie réservée pendant le débogage |

### Pont GDB série : Windows + WSL2

```mermaid
flowchart LR
    AI["Client IA"]
    Human["Terminal humain"]
    subgraph Windows
        Host["ChannelTerm Host"]
        COM["Port COM"]
        Host <--> COM
    end
    subgraph WSL2["WSL2 / Linux"]
        GDB["GDB compatible avec la cible"]
        Helper["Linux channelterm rsp-client"]
        GDB <--> Helper
    end
    Board["Carte Linux / gdbserver"]
    AI -->|"MCP : préparer et gérer"| Host
    AI -->|"Outil de processus : commandes GDB"| GDB
    Human ---|"attach / rapports IA"| Host
    Helper <-->|"TLS/TCP"| Host
    COM <-->|"RSP série"| Board
```

[Préparer le pont série](docs/getting-started/gdb-debugging.md#prepare-and-open) · [Connecter GDB depuis WSL2](docs/getting-started/gdb-debugging.md#connect-independent-gdb-from-wsl2)

Pour ce pont série, l’IA peut publier ses commandes réelles et observations via `debug_bridge_report` dans le terminal attaché. Ces entrées sont étiquetées comme rapports IA, pas comme un enregistrement automatique complet de GDB.

### Console série partagée + GDB par Ethernet

```mermaid
flowchart LR
    AI["Client IA"]
    Human["Terminal humain"]
    Host["ChannelTerm Host"]
    GDB["GDB du poste de travail: WSL2 / Linux / Windows / macOS"]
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

[Connexion TCP](docs/getting-started/gdb-debugging.md#shared-serial-console-with-tcp-gdb)

Cette voie TCP rejoint directement gdbserver, sans `rsp-client` ni `debug_bridge_*`. Humains et IA voient l’activité série partagée ; les commandes et résultats de GDB externe restent dans la sortie du débogueur et ne sont pas automatiquement recopiés dans le terminal série.

## Fonctionnement

Une référence comme `SER-1` appartient au Host qui l’a créée. Arrêter le Host ferme ses sessions. [vue d’ensemble de l’architecture](docs/architecture/overview.md)

Les lecteurs disposent de curseurs indépendants. Les écritures brutes sont sérialisées, sans coordination du sens des commandes shell. Les baux applicatifs bloquent temporairement les autres écritures pendant les commandes, transferts et débogages. Voir les [Sessions partagées](docs/getting-started/shared-session.md) pour la propriété et la concurrence.

## Configuration

`config.toml` contient les profils série, la politique de connexion, les alias SSH et les associations de clés. Lorsque vous enregistrez une connexion, ChannelTerm mémorise [l’encodage de la fenêtre](docs/reference/configuration.md#connection-aliases) par alias, séparément pour le port série et SSH. Les mots de passe SSH ne sont pas écrits dans le fichier de configuration.

Cet exemple sélectionne une clé gérée selon le compte, l’hôte et le port. L’association contient uniquement le nom de la clé.

```toml
[ssh.bindings]
"root@board.example:2222" = "vendor_key"
```

`state.json` conserve l’identité des appareils. Gardez `http-auth-token` secret. [Profils série](docs/getting-started/serial-profiles.md) · [Configuration et chemins](docs/reference/configuration.md)

## Documentation

- [Index de la documentation](docs/README.md)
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

Les connexions série et les shells SSH PTY sont des Transports implémentés ; des clients de fichiers dédiés SFTP et SCP traditionnel sont également disponibles. SSH exec arbitraire, Telnet et une coordination plus forte entre plusieurs clients en écriture restent des orientations futures, et non des fonctionnalités implémentées ou des engagements de livraison.

ChannelTerm n’implémente actuellement ni JTAG/OpenOCD, ni périphériques série virtuels, ni IA intégrée, ni orchestration multi-agents.

## Licence

ChannelTerm est distribué sous [licence Apache 2.0](LICENSE).
