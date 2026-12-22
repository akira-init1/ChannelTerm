[English](README.md) | [Deutsch](README.de.md) | [Español](README.es.md) | [Français](README.fr.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | [Русский](README.ru.md) | [简体中文](README.zh-CN.md) | [繁體中文](README.zh-TW.md)

# <img src="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/logo/channelterm-logo-12-channels.svg" width="44" height="44" align="absmiddle" alt=""> ChannelTerm

[![Release](https://img.shields.io/github/v/release/akira-init1/ChannelTerm)](https://github.com/akira-init1/ChannelTerm/releases/latest)
[![Go](https://img.shields.io/github/go-mod/go-version/akira-init1/ChannelTerm)](go.mod)
[![License](https://img.shields.io/github/license/akira-init1/ChannelTerm)](LICENSE)
[![CI](https://github.com/akira-init1/ChannelTerm/actions/workflows/ci.yml/badge.svg)](https://github.com/akira-init1/ChannelTerm/actions/workflows/ci.yml)

**Depure su placa con IA. Siga en el mismo terminal.**

ChannelTerm permite compartir un terminal serie o SSH real con su cliente de IA. Lea la misma salida del dispositivo, siga los comandos de terminal de la IA y túrnese para operar la placa. Funciona en Windows, Linux y macOS y conecta clientes de IA externos mediante MCP.

> Este documento es el punto de entrada en español. El [README en inglés](README.md), el código
> fuente actual y `channelterm --help` son la referencia para el comportamiento, las opciones y la
> compatibilidad.

[Demostraciones](#demos) · [Instalación y desinstalación](#instalación-y-desinstalación) · [Inicio rápido](#inicio-rápido) · [⭐ Configurar un cliente de IA](#ai-client) · [Depurar varias placas en un solo Host](#depurar-varias-placas-en-un-solo-host) · [Aislar sesiones con varios Hosts](#aislar-sesiones-con-varios-hosts) · [Transferencia de archivos](#transferencia-de-archivos) · [Depuración remota con GDB](#depuración-remota-con-gdb)

<a id="demos"></a>

## Comparta la terminal con la IA

Ambas demostraciones reproducen datos de ejemplo en terminales nativas. El bloque `AI` identifica los comandos de la IA. Escriba los suyos en el indicador de la shell.

### Del puerto serie a SSH · Windows Terminal × Jetson Nano

1. Conéctese a `COM4`. La IA consulta la arquitectura del procesador con `uname -m`. A continuación, ejecute `hostname`.
2. Pulse `Ctrl+]` y luego `q` para salir de la sesión. Cuando aparezca `Detached.`, conéctese a la misma placa por SSH desde la misma ventana de PowerShell.
3. La IA comprueba `eth0` y usted consulta su dirección IPv4. La barra inferior pasa de `SER-1` a `SSH-1`.

<p align="center">
  <a href="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-windows-jetson-nano-serial-ssh.gif"><img src="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-windows-jetson-nano-serial-ssh.gif" width="720" alt="Del puerto serie a SSH · Windows Terminal × Jetson Nano"></a>
</p>

### Diagnóstico del controlador de la cámara · VS Code × i.MX 95

1. Suba el script de diagnóstico `probe.sh` a la placa por el puerto serie.
2. La IA ejecuta el script y detecta que no se pudo leer el ID del chip IMX219. Al comprobar el controlador, el resultado `unbound` indica que no está vinculado.
3. Descargue `probe.log`. En cada transferencia, `MATCH` indica que las sumas SHA-256 local y remota coinciden.

<p align="center">
  <a href="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-vscode-imx95-kernel.gif"><img src="https://raw.githubusercontent.com/akira-init1/assets/main/ChannelTerm_assets/Readme/channelterm-vscode-imx95-kernel.gif" width="720" alt="Diagnóstico del controlador de la cámara · VS Code × i.MX 95"></a>
</p>

<details>
<summary>Comandos de la IA e historial de la shell</summary>

La salida depende del dispositivo. La CLI genera el bloque local `AI` a partir de eventos de la Session. El bloque no se añade al flujo de bytes del dispositivo ni a la salida almacenada del terminal.

Cuando Bash espera una orden, `terminal_exec` evita que el comando de la IA se guarde en el historial de la shell actual. Para las pulsaciones de teclas y los programas interactivos, `terminal_write` conserva el comportamiento habitual del dispositivo en cuanto al eco y al historial.

</details>

## Funciones principales

| Tarea | Opciones |
| --- | --- |
| [Depuración en Linux](#depuración-remota-con-gdb) | Use GDB gestionado, un puente serie o GDB por red. |
| [Diagnóstico del kernel](#ai-client) | Investigue fallos de arranque, errores de controladores y caídas del kernel con [`cterm-kernel-debug`](.agents/skills/cterm-kernel-debug/SKILL.md). |
| [Transferencia de archivos](#transferencia-de-archivos) | Verifique las transferencias serie con SHA-256 o use conexiones SFTP/SCP independientes. |
| [Varias placas](#aislar-sesiones-con-varios-hosts) | Asigne un Host MCP local a cada placa y seleccione dispositivos en varios Hosts con un solo conjunto de [Skills](#cómo-elige-la-ia-el-dispositivo). |

Para ventanas de arranque cortas, el Host puede interrumpir U-Boot y verificar el prompt. Exporte un ZIP de diagnóstico con bytes sin procesar opcionales para investigar fallos. [Flujo de U-Boot y diagnóstico](docs/getting-started/serial-terminal.md#enter-u-boot-and-export-evidence).

## Instalación y desinstalación

### Plataformas compatibles

| Sistema | Versión mínima | Arquitectura |
| --- | --- | --- |
| Windows | 10 / Server 2016 | `amd64` · `arm64` |
| Linux | Kernel 3.2 | `amd64` |
| Linux | Kernel 3.7 | `arm64` |
| macOS | 12 Monterey | `amd64` (Intel) · `arm64` (Apple silicon) |

Las [versiones mínimas](docs/development/building-and-testing.md#minimum-host-os-versions) se aplican al equipo que ejecuta ChannelTerm compilado con Go 1.26.x. La placa puede usar otro sistema operativo.

### Descarga

Descarga el archivo para tu sistema desde [Releases](https://github.com/akira-init1/ChannelTerm/releases/latest). En el nombre, `<version>` indica la versión sin la `v` inicial y `<arch>` es `amd64` o `arm64`.

| Sistema | Archivo |
| --- | --- |
| Windows | `channelterm_<version>_windows_<arch>.zip` |
| Linux | `channelterm_<version>_linux_<arch>.tar.gz` |
| macOS | `channelterm_<version>_macos_<arch>.tar.gz` |

Verifica el archivo con `SHA256SUMS` de la misma versión y descomprímelo.

### Instalación

Ejecuta el comando para tu sistema en la carpeta extraída. No hace falta renombrar el ejecutable ni instalar Go.

**Windows**

```powershell
.\channelterm.exe install
```

**Linux / macOS**

```bash
./channelterm install
```

Abre un terminal nuevo y ejecuta `cterm version`. Tu cuenta ya dispone de `channelterm` y su forma abreviada `cterm`.

[Compilar desde el código fuente](docs/getting-started/build.md) · [Opciones de instalación](docs/reference/cli.md#install-and-uninstall)

### Desinstalación

Elimina los comandos instalados y la entrada de PATH añadida por el instalador. Tus datos se conservan.

```bash
cterm uninstall
```

Para borrar también la configuración predeterminada, el estado de los dispositivos y el token HTTP local, ejecuta el siguiente comando y confirma la operación. Se conservan las claves SSH y los registros en los clientes de IA.

```bash
cterm uninstall --purge
```

## Inicio rápido

Elige el puerto serie o SSH. Al conectar, se inicia el Host local predeterminado si hace falta.

| Comando | Información en el terminal |
| --- | --- |
| `cterm serial list` | Puertos serie detectados y perfiles guardados |
| `cterm ssh list` | Sesiones SSH activas y destinos guardados |
| `cterm list` | Dispositivos locales, perfiles guardados y sesiones activas |

### Puerto serie

Elige un comando según tu sistema, ajusta el puerto y la velocidad de la placa y guarda la configuración como `imx6ull`.

| OS | Comando |
| --- | --- |
| Windows | `cterm serial COM8 --baud 115200 --save imx6ull` |
| Linux | `cterm serial /dev/ttyUSB0 --baud 115200 --save imx6ull` |
| macOS | `cterm serial /dev/cu.usbserial-110 --baud 115200 --save imx6ull` |

Pulsa `Ctrl+] q` para salir de la ventana. Usa `cterm serial` para ver los puertos detectados y los perfiles guardados. Con `cterm serial imx6ull` puedes volver a la sesión o conectar de nuevo. Añade `--private` para abrir un puerto libre sin compartirlo.

```text
imx6ull  SER-1 | COM8 | 115200                  Ctrl+] Menu
```

### SSH

Sustituye la cuenta y la dirección. SSH usa el puerto `22` por defecto. Para elegir otro, usa por ejemplo `-p 2222`. Verifica la huella antes de aceptar una clave de servidor nueva o modificada. Introduce las contraseñas solo en el terminal.

```bash
cterm ssh root@192.0.2.8
```

En terminales compatibles, la salida se desplaza sobre una barra fija.

```text
SSH-1  root@192.0.2.8:22                        Ctrl+] Menu
```

Usa `--label imx6ull` para mostrar un nombre antes de la referencia de sesión. Para volver a conectarte con un alias, pulsa `Ctrl+] s` y guarda la conexión SSH como `imx6ull`. La próxima vez, ejecuta `cterm ssh imx6ull`.

Usa `cterm ssh root@192.0.2.8 --private` para abrir una shell privada a la que no puedan unirse otros clientes.

### Salir, conservar la sesión y volver

Abre el menú con `Ctrl+]` y pulsa `q` para salir.

**¿Quieres dejar la conexión a un agente?** Pulsa `Ctrl+]`, activa `Keep: On` con `k` y pulsa `q`. Para volver, ejecuta `cterm list -i`, elige la sesión con ↑↓ y pulsa Enter. En la lista, `k` alterna la retención, `x` pide confirmación para cerrar la sesión para todos y `q` sale de la lista.

| Objetivo | Comando |
| --- | --- |
| Ver por qué sigue activo el Host | `cterm mcp status` o `cterm mcp status --watch` |
| Consultar la configuración del próximo inicio | `cterm mcp config show` |
| Conservar una sesión o quitar la protección | `cterm keep SER-1` o `cterm unkeep SER-1` |
| Dar 30 segundos para volver | `cterm mcp config set idle-timeout 30` |
| Inactividad de sesiones abiertas por el agente en cualquier Host bajo demanda hasta que se conecte un terminal (300 segundos por defecto) | `cterm mcp config set agent-idle-timeout 300` |
| Conservar siempre las sesiones al salir | `cterm mcp config set keep-detached true` |
| Restaurar el cierre automático al salir (predeterminado) | `cterm mcp config set keep-detached false` |
| Restablecer la espera a 0 segundos (predeterminado) | `cterm mcp config set idle-timeout 0` |

- **v0.5.0** Al salir de la última ventana, el Host y la sesión siguen activos. El puerto serie sigue ocupado o la conexión SSH queda abierta.
- **v0.6.0** Por defecto, al salir de la última ventana se libera el puerto o se desconecta SSH de inmediato. El Host bajo demanda se cierra cuando queda vacío. Si hay tareas activas, `Ctrl+] q` permite desconectar con `q`, conservar la sesión y salir con `k` o cancelar con `Esc`. Cerrar la ventana directamente omite el aviso y puede interrumpir tareas si Keep está desactivado.

`idle-timeout` indica cuántos segundos esperar desde que la sesión queda inactiva. Con `0` (valor predeterminado) se cierra de inmediato. Con `30` tienes 30 segundos para volver. Los ajustes se aplican al próximo Host. Los Hosts iniciados manualmente, al iniciar sesión o al arrancar el sistema siguen activos.

[Gestión de sesiones (`cterm list --interactive`)](docs/reference/cli.md#list) · [Ajustes de cierre](docs/reference/configuration.md#automatic-host-lifetime)

### Unirse desde otro terminal

Usa las referencias de `cterm list` o copia el comando que aparece junto a `Attach:`. Elige uno de estos dos ejemplos.

```bash
cterm attach SER-1
cterm attach SSH-1
```

**Atajos fuera de las transferencias y la depuración**

```text
Ctrl+C      Enviar 0x03 al terminal remoto
Ctrl+]      Abrir el menú del terminal
Ctrl+] b    Cambiar la velocidad del puerto serie al confirmar, sin guardarla
Ctrl+] e    Elegir la codificación de texto de esta ventana
Ctrl+] n    Cambiar solo el alias de la sesión actual
Ctrl+] s    Revisar y guardar la conexión en config.toml
Ctrl+] k    Alternar la retención temporal
Ctrl+] x    Confirmar el cierre para todos
Ctrl+] q    Salir de esta ventana
Ctrl+] ?    Mostrar la ayuda local de secuencias de escape
```

Si la conexión no tiene alias, pulsa `Ctrl+] s`, escribe `imx6ull` en `Alias>` y pulsa Intro para revisar los datos. Pulsa Intro de nuevo para guardar o Esc para cancelar. `Modified` indica que los ajustes actuales difieren del perfil guardado. Revisa los cambios y pulsa `y` para actualizarlo. [Ejemplo del menú serie](docs/getting-started/serial-terminal.md#save-a-connection-from-the-menu)

Al actualizar un perfil o cambiar la velocidad de un puerto compartido, `y` confirma y Esc cancela. Intro mantiene abierta la vista previa. `Unavailable` indica que no se pudo verificar el perfil.

### Host en segundo plano e inicio automático

| Modo | Cuándo usarlo | Cómo iniciarlo |
| --- | --- | --- |
| Bajo demanda (predeterminado) | Depuración ocasional con cierre automático por inactividad | Conéctate por puerto serie o SSH |
| En segundo plano | Permite que un agente se conecte tras cerrar el terminal | Si el Host está detenido, ejecuta `cterm mcp start` |
| Al iniciar sesión | Arranca cada vez que inicias sesión | `cterm mcp autostart enable` |
| Al arrancar el sistema | Funciona sin que nadie inicie sesión | `cterm mcp autostart enable --boot` |

Usa `cterm mcp status` para consultar el estado y `cterm mcp stop` para detener el Host y todas sus sesiones.

Ejecuta `cterm install` y elige un modo de inicio automático. Sustituye `enable` por `status` para comprobar el ajuste o por `disable` para desactivarlo. [El arranque con el sistema requiere permisos de administrador](docs/reference/cli.md#host-autostart).

<a id="ai-client"></a>

## ⭐ Configurar un cliente de IA

```bash
cterm init --mcp
```

Pulsa Intro para elegir HTTP y recarga los clientes detectados (Codex, Claude Code, OpenCode o Zoo Code). Mantén privada la configuración generada. El registro no inicia un Host ni instala Skills.

Elige `3` para usar stdio compartido. Si el Host está desconectado, pide al agente que llame a `host_start` y autoriza ese inicio en el cliente. Si el cliente no admite la confirmación, ejecuta `cterm mcp start` localmente.

[Instala las Skills necesarias](docs/getting-started/mcp-server.md#install-the-bundled-agent-skill) una vez por cliente, incluso si usas varios Hosts.

| Skill | Tarea |
| --- | --- |
| [`cterm-serial-debug`](.agents/skills/cterm-serial-debug/SKILL.md) | Diagnosticar una consola serie compartida |
| [`cterm-ssh-debug`](.agents/skills/cterm-ssh-debug/SKILL.md) | Buscar un destino SSH y abrir o reutilizar su shell |
| [`cterm-file-transfer`](.agents/skills/cterm-file-transfer/SKILL.md) | Transferir y verificar archivos desde la CLI |
| [`cterm-gdb-debug`](.agents/skills/cterm-gdb-debug/SKILL.md) | Elegir la conexión GDB y depurar un programa Linux |
| [`cterm-kernel-debug`](.agents/skills/cterm-kernel-debug/SKILL.md) | Diagnosticar problemas de arranque, controladores y fallos del núcleo Linux |

El Host HTTP escucha en `127.0.0.1:37099` por defecto y requiere un token. Protege las [conexiones de red](docs/getting-started/mcp-server.md#listen-on-a-lan) con TLS y controles de acceso.

Si el cliente muestra [HTTP 401 Unauthorized](docs/getting-started/mcp-server.md#troubleshoot-http-401), comprueba la dirección MCP seleccionada y el token Bearer.

## Depurar varias placas en un solo Host

Un Host gestiona cinco sesiones independientes en cuatro dispositivos. Puedes compartir `SSH-1` con la IA mientras mantienes abierta la consola serie (`SER-1`) del dispositivo A.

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

Cada cliente lee de forma independiente, por lo que la IA no consume la salida que está observando. ChannelTerm muestra las escrituras de terminal de la IA; los depuradores externos tienen sus propias [reglas de visibilidad](#depuración-remota-con-gdb).

## Aislar sesiones con varios Hosts

Un solo Host permite depurar varias placas a la vez. Para separar las sesiones por proyecto, inicia un Host MCP local en un puerto distinto para cada proyecto. Los Hosts pueden compartir configuración y credenciales. Usar puertos distintos por sí solo no restringe el acceso.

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

Mantén la placa A en el Host predeterminado del puerto `37099`. Para la placa B, ejecuta cada línea en una terminal distinta. Deja el primer comando en ejecución y sustituye `COM9` y `board-b.example` por el puerto y la dirección de la placa B.

```bash
cterm mcp --transport http --listen 127.0.0.1:37999
cterm serial COM9 --baud 1500000 --save rk3588 --endpoint 37999
cterm ssh root@board-b.example -p 22 --endpoint 37999
cterm list --endpoint 37999
```

`--listen` inicia el Host de B. `--endpoint 37999` selecciona `http://127.0.0.1:37999/mcp`. `-p` es el puerto SSH de la placa.

Si A ya está registrado como `channelterm`, añade solo B por HTTP y recarga el cliente. [Registros con nombre](docs/getting-started/mcp-server.md#register-more-than-one-local-host)

```bash
cterm init --mcp --name rk3588 --endpoint 37999
```

### Cómo elige la IA el dispositivo

Las Skills indican a la IA que verifique el dispositivo y el tipo de conexión antes de leer la salida. El nombre del registro o un alias guardado no bastan para identificar una sesión activa.

| Solicitud o evento | Comportamiento esperado |
| --- | --- |
| Leer la consola serie de `rk3588` | Comprobar que el alias corresponde a `COM9` y leer solo la sesión verificada de B. |
| Leer `SER-1` | Preguntar qué Host usar antes de leer las sesiones. |
| Solicitar SSH con solo un alias serie | Pedir el destino SSH sin acceder a otras shells. |
| El Host B se desconecta | Detenerse y volver a comprobar B cuando regrese, sin cambiar a A. |

### Cerrar una sesión o detener un Host

Comprueba los números con `list`. Si ambos tienen `SER-1`, ejecuta la primera línea para ver las opciones y cancela con `q`. La segunda cierra solo la sesión serie de B para todos.

```bash
cterm close SER-1
cterm close SER-1 --endpoint 37999
```

```text
1  http://127.0.0.1:37099/mcp  SER-1  COM8  imx6ull  115200
2  http://127.0.0.1:37999/mcp  SER-1  COM9  rk3588  1500000
Select a session to close [1-2, q to cancel]
```

En `cterm mcp --stop`, elige `127.0.0.1:37999`, revisa las sesiones restantes y confirma. Como alternativa usa `cterm mcp --stop --endpoint 37999`. A sigue activo.

Solo se descubren Hosts locales administrables. Las sesiones, los números y el historial son independientes. Una cuenta puede compartir tokens, claves y configuración. Separar puertos no limita los permisos de acceso al dispositivo. [Administrar Hosts locales](docs/reference/cli.md#local-host-management)

## Claves SSH

### Clave predeterminada

Ejecuta `cterm setup key` para crear la clave de acceso a la placa y mostrar la clave pública. Añádela una vez a `~/.ssh/authorized_keys` de la cuenta de la placa para usarla con SSH, SFTP, SCP y MCP. Al repetir el comando se muestra la misma clave pública.

ChannelTerm guarda los archivos de claves en `ssh/identities/` dentro del [directorio de configuración](docs/reference/configuration.md#paths). En Windows la ruta es `%APPDATA%\channelterm\ssh\identities\`.

La clave privada predeterminada se llama `ChannelTerm_ed25519` y la pública `ChannelTerm_ed25519.pub`. No requieren una entrada en `config.toml`. Copia solo la clave pública a la placa.

### Importar una clave existente (opcional)

Si la placa ya acepta otra clave, sustituye la ruta de Windows y `board.example` del ejemplo. `--import` copia la clave en `ssh/identities/` con el nombre `vendor_key` y conserva el archivo original. `cterm ssh key bind` guarda en `config.toml` solo el nombre de la clave para esa combinación de cuenta, host y puerto.

```powershell
cterm setup key --name vendor_key --import "D:\keys\vendor_ed25519"
cterm ssh key bind vendor_key root@board.example -p 2222
```

### Selección de clave al iniciar sesión

La opción `-i PATH` tiene prioridad sobre una asociación coincidente. Si no se indica ninguna de las dos, ChannelTerm usa la clave predeterminada. Si falta, el terminal local puede pedir una contraseña cuando el servidor lo permite. Si falta una clave asociada, se produce un error.

`cterm ssh list` muestra los destinos activos, los alias guardados, las asociaciones de claves y la clave del próximo inicio de sesión. [Acceso SSH y verificación del servidor](docs/getting-started/ssh-terminal.md)

## Transferencia de archivos

### Puerto serie · SER-1

En el terminal serie compartido, pulsa `Ctrl+] f` para abrir el menú de transferencia o ejecuta estos comandos en otra ventana.

```bash
cterm file send firmware.bin --session SER-1
cterm file receive /tmp/log.txt ./log.txt --session SER-1
```

Las transferencias requieren una shell Linux inactiva y las herramientas del [flujo de transferencia](docs/getting-started/file-transfer.md). Verifican SHA-256 y eligen un nombre nuevo en lugar de sobrescribir un destino existente. Durante una transferencia, `Ctrl+C` en una conexión compartida pide confirmar la cancelación; las demás escrituras siguen bloqueadas hasta que la limpieza libera la concesión.

### SFTP / SCP

```bash
cterm sftp user@192.0.2.8 put ./firmware.bin /tmp/firmware.bin
cterm scp user@192.0.2.8 get /tmp/log.txt ./log.txt
```

Estos comandos usan la misma autenticación por clave/contraseña y verificación del servidor que SSH,
con una conexión independiente de las Sessions de terminal. Reemplazar archivos requiere
`--overwrite`. Consulta [transferencia de archivos](docs/getting-started/file-transfer.md#sftp-and-scp-over-ssh)
para las reglas de directorios, cancelación y límites.

## Depuración remota con GDB

Elija cómo llega el depurador al programa Linux. Cada opción requiere herramientas compatibles con el destino y símbolos correspondientes.

| Opción | Conexión GDB | Consola / Session durante la depuración |
| --- | --- | --- |
| [Puente serie](#puente-gdb-serie-windows--wsl2) | GDB de la estación → ChannelTerm → puerto serie de la placa; ejemplo Windows + WSL2 abajo | Reservada para GDB hasta restaurarla |
| [Consola serie + TCP](#consola-serie-compartida--gdb-por-ethernet) | GDB de la estación → red de la placa; WSL2, Linux, Windows o macOS con GDB compatible | Disponible para shell/registros independientes |
| [GDB/MI administrado](docs/getting-started/gdb-debugging.md#managed-native-linux-prerequisites) | MCP controla GDB; Host, shell, herramientas y ELF en un mismo Linux nativo | Session seleccionada reservada durante la depuración |

### Puente GDB serie: Windows + WSL2

```mermaid
flowchart LR
    AI["Cliente IA"]
    Human["Terminal humano"]
    subgraph Windows
        Host["ChannelTerm Host"]
        COM["Puerto COM"]
        Host <--> COM
    end
    subgraph WSL2["WSL2 / Linux"]
        GDB["GDB compatible con el destino"]
        Helper["Linux channelterm rsp-client"]
        GDB <--> Helper
    end
    Board["Placa Linux / gdbserver"]
    AI -->|"MCP: preparar y gestionar"| Host
    AI -->|"Herramienta de procesos: comandos GDB"| GDB
    Human ---|"attach / informes IA"| Host
    Helper <-->|"TLS/TCP"| Host
    COM <-->|"RSP serie"| Board
```

[Preparar el puente serie](docs/getting-started/gdb-debugging.md#prepare-and-open) · [Conectar GDB desde WSL2](docs/getting-started/gdb-debugging.md#connect-independent-gdb-from-wsl2)

En este puente serie, la IA puede publicar comandos reales y observaciones mediante `debug_bridge_report` para seguirlos en el terminal conectado. Las entradas se identifican como informes de IA, no como un registro automático completo de GDB.

### Consola serie compartida + GDB por Ethernet

```mermaid
flowchart LR
    AI["Cliente IA"]
    Human["Terminal humano"]
    Host["ChannelTerm Host"]
    GDB["GDB de la estación de trabajo: WSL2 / Linux / Windows / macOS"]
    subgraph Board["Placa Linux"]
        Console["Shell serie / registros"]
        Server["gdbserver"]
    end
    Human ---|"attach"| Host
    AI -->|"MCP"| Host
    AI -->|"Herramienta de procesos: comandos GDB"| GDB
    Host <-->|"Serie"| Console
    GDB <-->|"TCP / Ethernet"| Server
```

[Conectar por TCP](docs/getting-started/gdb-debugging.md#shared-serial-console-with-tcp-gdb)

Esta ruta TCP conecta directamente con gdbserver, sin `rsp-client` ni `debug_bridge_*`. Personas e IA ven la actividad serie compartida; los comandos y resultados de GDB externo permanecen en la salida del depurador y no se reflejan automáticamente en el terminal serie.

## Cómo funciona

Las referencias como `SER-1` solo son válidas en su Host. Al detenerlo se cierran sus sesiones. [descripción de la arquitectura](docs/architecture/overview.md)

Cada lector tiene cursores independientes. Las escrituras en bruto se serializan, pero no coordinan el significado de los comandos de shell. Las concesiones de la aplicación bloquean temporalmente a otros escritores durante comandos, transferencias y depuración. Consulte [Sessions compartidas](docs/getting-started/shared-session.md) para propiedad y concurrencia.

## Configuración

`config.toml` guarda perfiles serie, políticas de conexión, alias SSH y asociaciones de claves. Al guardar una conexión, ChannelTerm recuerda la [codificación de la ventana](docs/reference/configuration.md#connection-aliases) por alias, por separado para el puerto serie y SSH. Las contraseñas SSH no se escriben en el archivo de configuración.

Este ejemplo selecciona una clave gestionada según la cuenta, el host y el puerto. La asociación solo guarda el nombre de la clave.

```toml
[ssh.bindings]
"root@board.example:2222" = "vendor_key"
```

`state.json` mantiene la identidad de los dispositivos. Protege `http-auth-token`. [Perfiles serie](docs/getting-started/serial-profiles.md) · [Configuración y rutas](docs/reference/configuration.md)

## Documentación

- [Índice de documentación](docs/README.md)
- [Uso del terminal serie](docs/getting-started/serial-terminal.md)
- [Flujo de shell SSH](docs/getting-started/ssh-terminal.md)
- [Compartir una Session](docs/getting-started/shared-session.md)
- [Flujo de transferencia de archivos](docs/getting-started/file-transfer.md)
- [Servidor MCP](docs/getting-started/mcp-server.md)
- [Flujo de depuración GDB](docs/getting-started/gdb-debugging.md)
- [Referencia de CLI](docs/reference/cli.md)
- [Referencia de herramientas MCP](docs/reference/mcp-tools.md)
- [Identificadores y referencias](docs/reference/identifiers.md)
- [Descripción de la arquitectura](docs/architecture/overview.md)

La salida `--help` del programa en ejecución es la referencia para los indicadores exactos y sus valores predeterminados.

## Hoja de ruta

Las conexiones serie y las shells SSH PTY son Transports implementados; también están disponibles clientes dedicados de archivos SFTP y SCP tradicional. SSH exec arbitrario, Telnet y una coordinación más fuerte entre múltiples escritores siguen siendo direcciones futuras, no funciones implementadas ni compromisos de lanzamiento.

ChannelTerm no implementa actualmente JTAG/OpenOCD, dispositivos serie virtuales, una IA integrada ni orquestación de múltiples agentes.

## Licencia

ChannelTerm se distribuye bajo la [licencia Apache 2.0](LICENSE).
