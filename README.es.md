[English](README.md) | [Deutsch](README.de.md) | [Español](README.es.md) | [Français](README.fr.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | [Русский](README.ru.md) | [简体中文](README.zh-CN.md) | [繁體中文](README.zh-TW.md)

# ChannelTerm

**Terminales serie y SSH para el trabajo diario y la depuración de dispositivos**

Use la GUI o la CLI en Windows, Linux o macOS sin un cliente de IA. Mediante MCP, un agente autorizado puede leer un terminal o realizar transferencias SSH independientes sin supervisión. Una persona puede observar la salida del dispositivo y tomar el control del terminal compartido. Cada agente puede tener credenciales y permisos que se revocan por separado.

Guarda un puerto serie o un destino SSH con un alias y elige qué credenciales de agente pueden verlo. Una vez que el Host verifica la vinculación, el agente puede usar ese alias para leer la salida del terminal, enviar datos de entrada o transferir archivos. Cada operación requiere su propio permiso. Las conexiones son manuales por defecto. Un administrador puede permitir que un agente solicite una conexión SSH con clave de servidor verificada durante la ejecución del Host actual o después de reiniciar el Host designado. El administrador puede autorizar por separado operaciones de terminal y transferencias por protocolo y sentido para que el agente inicie tareas nuevas tras el reinicio. Las tareas del dispositivo nunca se repiten automáticamente. En los Channels guardados, el administrador puede consultar los permisos efectivos de cada Agent y revocar a la vez los permisos temporales y persistentes de una operación. Sin GUI puede usar `channelterm grants`. [Gestionar canales guardados](docs/reference/cli.md#saved-channels).

Con GDB, la IA puede establecer puntos de interrupción, recorrer programas Linux y consultar variables. Conecte el puerto serie en Windows y ejecute GDB en WSL2, o mantenga la consola compartida mientras GDB usa Ethernet. Para abrir un puente GDB externo, el agente necesita el permiso `rsp` en el registro serie. [Elija una configuración](#gdb-debugging).

> Este documento es el punto de entrada en español. El [README en inglés](README.md), el código
> fuente actual y `channelterm --help` son la referencia para el comportamiento, las opciones y la
> compatibilidad.

Para ventanas de arranque cortas, el Host puede interrumpir U-Boot y verificar el prompt. Exporte un ZIP de diagnóstico con bytes sin procesar opcionales para investigar fallos. Los agentes necesitan el permiso `uboot` en el registro serie. [Flujo de U-Boot y diagnóstico](docs/getting-started/serial-terminal.md#enter-u-boot-and-export-evidence).

Todas las Sessions usan ahora control de operaciones autenticado. Los clientes CLI/Electron actuales se adaptan automáticamente; los escritores antiguos y stdio sin registro deben migrar. La toma de control manual detiene las operaciones de terminal que entran en conflicto antes de la recuperación. La entrada del agente en ese terminal queda suspendida hasta que se autorice expresamente. Las transferencias de archivos SSH con autorización independiente pueden continuar o iniciarse durante la toma de control. Una recuperación no confirmada puede cerrar la Session; nunca se reenvían las entradas interrumpidas. Consulte la [guía de migración](docs/getting-started/http-authentication-migration.md#default-controlled-sessions).

En Electron, bloquear el acceso de la IA protege una conexión guardada incluso después de reconectarla. Tras una toma de control temporal, el agente puede esperar una autorización explícita durante tres minutos de forma predeterminada. Consulte el [directorio y los controles de terminales](docs/reference/gui-menus.md#terminal-directory-and-naming).

En la página de bienvenida de Electron, abra **Integración de IA** para registrar el Host conectado en Codex, Claude Code o Pi. OpenCode se configura manualmente. Los agentes nuevos necesitan permiso explícito para leer un terminal. La escritura está deshabilitada de forma predeterminada. Abra **Permisos de agentes** en la lista de identidades para autorizar operaciones en los dispositivos de este Host. [Conectar un agente](docs/reference/gui-menus.md#ai-integration).

## ¿Por qué ChannelTerm?

Mantenga su terminal abierto mientras la IA usa la misma conexión al dispositivo:

```text
                         +---- Human terminal
                         |
Serial device ---- Session
                         |
                         +---- AI / MCP client
```

Cada observador tiene su propio cursor de salida. La CLI conectada muestra una vista previa de las entradas del agente. Electron muestra la salida del dispositivo y el origen y número de bytes de cada escritura en el panel de actividad. [Visibilidad del depurador externo](#gdb-debugging).

## Qué permite hacer

- **Comparta la consola:** personas e IA/MCP usan una Session serie o SSH.
- **Siga el trabajo:** Vea la entrada del agente junto a la salida del dispositivo en la CLI conectada.
- **Depure programas Linux:** con GDB administrado, puente serie o GDB por red.
- **Transfiera archivos:** por la Session serie compartida con SHA-256 o mediante conexiones SFTP/SCP dedicadas.
- **Empiece con un attach:** `channelterm attach` puede crear automáticamente el Host local compartido.

## Instalación

Descarga de [Releases](https://github.com/akira-init1/ChannelTerm/releases) el archivo para tu sistema
operativo y arquitectura y verifícalo con `SHA256SUMS` de la misma versión. Descomprímelo y ejecuta
`.\channelterm.exe install` en Windows o `./channelterm install` en Linux/macOS desde el directorio
extraído. Los binarios precompilados no requieren Go.

Compilar desde el código fuente requiere Go 1.26 o posterior. Usa una versión con parches que siga
siendo compatible y compila desde la raíz del repositorio:

```bash
git clone https://github.com/akira-init1/ChannelTerm.git
cd ChannelTerm
go build ./cmd/channelterm
./channelterm install
```

`install` copia el binario en ejecución a la ubicación estándar de programas del usuario actual,
crea los comandos `channelterm` y `cterm`, añade su directorio al PATH del usuario solo cuando es
necesario e inicializa una configuración mínima si no existe. Abre un terminal nuevo si cambia el
PATH. `channelterm uninstall` elimina los comandos y el cambio de PATH propiedad del instalador,
pero conserva los datos del usuario. `channelterm uninstall --purge` exige una confirmación explícita
antes de eliminar la configuración, el estado de dispositivos y la credencial HTTP local.

La instalación muestra la versión instalada y la de destino y conserva las definiciones de agentes modificadas. Usa `cterm registry list` para consultarlas o `cterm registry add my-agent` para crear un borrador propio. [Registro de agentes](docs/reference/cli.md#agent-registry).

Los destinos de escritorio compatibles son Windows, Linux y macOS en amd64/arm64. Consulta
[Compilar e instalar desde el código fuente](docs/getting-started/build.md), el contrato completo de
[`install` / `uninstall`](docs/reference/cli.md#install-and-uninstall), las
[ubicaciones de configuración](docs/reference/configuration.md) y
[Compilación y pruebas](docs/development/building-and-testing.md).

La versión candidata sin firmar se validó para uso controlado en Windows amd64 y Linux amd64 (WSL2). [Alcance de la validación por plataforma y comprobaciones pendientes](docs/development/building-and-testing.md#release-candidate-validation-at-7b30bbc).

## Inicio rápido: un comando, un terminal

Enumera los dispositivos serie detectados, los Profile guardados y, cuando esté disponible el Host
HTTP predeterminado, sus Sessions:

```bash
channelterm list
```

No es necesario que el Host esté en ejecución. Si no está disponible, `list` informa que MCP está
offline y sigue mostrando los dispositivos y Profile locales.

Consulta la [referencia de CLI](docs/reference/cli.md#list) para ver el contrato completo de opciones.

Configuración opcional del agente. Para uso sin IA, pase al comando de su plataforma. Elija HTTP para registrar un agente instalado con su propia identidad. Defina la variable de entorno indicada con el archivo privado de credenciales y vuelva a cargar el agente. Para la configuración manual o remota, use `channelterm agent add`. La escritura requiere autorización explícita. [MCP](docs/getting-started/http-authentication-migration.md).

El Master Valve del Host se inicia cerrado. El operador usa `channelterm valve open` para permitir el acceso de IA ya autorizado y `channelterm valve close` para bloquearlo.

```bash
channelterm init --mcp
```

Seleccione la celda del agente y el transporte deseados (por ejemplo, `1a` para HTTP en la primera fila). Al confirmar, solo se configura ese agente. Aunque no haya agentes en el PATH, `L` muestra la lista completa y `M` las instrucciones de configuración manual.

Después ejecuta únicamente el comando correspondiente a tu plataforma:

```bash
# Windows
channelterm serial COM8 --baud 115200 --label board

# Linux
channelterm serial /dev/ttyUSB0 --baud 115200 --label board

# macOS
channelterm serial /dev/cu.usbserial-110 --baud 115200 --label board
```

Ese único comando `serial` abre el dispositivo serie y conecta el terminal actual. Si no hay un Host
compatible en el endpoint predeterminado, también inicia automáticamente un Host de Session MCP HTTP
local y temporal. La salida de inicio indica la referencia y el ID de la Session:

```text
Shared Session created: SER-1 (0123456789abcdef0123456789abcdef)
```

Para que un agente HTTP pueda leer la salida de este terminal temporal, conceda acceso de lectura al registro actual. Repita este paso al volver a conectar. Para que también pueda enviar datos, habilite la escritura para el agente y concédale permiso de escritura en este registro. [Conceder acceso al terminal temporal](docs/reference/cli.md#temporary-session-terminal-access).

Esta ruta rápida no requiere otro terminal para el servidor MCP. Mientras el attachment permanezca
abierto, un cliente MCP HTTP configurado puede usar `http://127.0.0.1:37099/mcp` y operar la misma
Session `SER-1`. El Host temporal y todas sus Sessions se detienen cuando finaliza el attachment que
lo creó.

`--label board` es un nombre visual opcional, no un identificador. Los demás clientes deben usar
`SER-1` o el ID opaco completo de la Session.

### Al salir del último terminal

Antes de conectarte, inicia uno de estos Hosts en otro terminal. La tabla supone la configuración
predeterminada y que el último usuario sale con `Ctrl+] q Enter` sin que ningún otro cliente o tarea use la
Session.

| Objetivo | Comando del Host | Resultado |
| --- | --- | --- |
| Liberar el puerto serie al terminar | `channelterm mcp --transport http` | El puerto se libera de inmediato. Si la Session es SSH, se cierra y no se puede volver al mismo shell. El Host termina tras unos 30 segundos de inactividad total. |
| Mantener solo el Host a la espera | `channelterm mcp --transport http --idle-exit-timeout 0s` | El Host sigue escuchando y libera el puerto o la Session SSH de inmediato. La siguiente conexión SSH abre un shell nuevo. |
| Conservar el Host y las Sessions abiertas | `channelterm mcp --transport http --idle-session-timeout 0s --idle-exit-timeout 0s` | El puerto sigue ocupado. Puedes volver al mismo shell SSH mientras el Host y la conexión SSH sigan activos. |

Cuando el Host muestra `MCP Streamable HTTP listening on http://127.0.0.1:37099/mcp`, ya acepta
clientes y puede permanecer en silencio. Para SSH, abre el shell desde otro terminal con
`channelterm ssh user@host.example --shared`. Para volver a un shell conservado, usa la referencia que
se mostró al abrirlo, por ejemplo `channelterm attach SSH-1`. Pulsa `Ctrl+C` en el terminal del Host
para cerrar todas sus Sessions.

### Flujos habituales

| Objetivo | Comando |
| --- | --- |
| Abrir una Session serie compartida e iniciar automáticamente un Host temporal | `channelterm serial COM8 --baud 115200` |
| Configurar un cliente de IA compatible para el Host HTTP compartido | `channelterm init --mcp` |
| Enumerar o unirse a una Session existente | `channelterm list --kind session` y después `channelterm attach SER-1` |
| Abrir una conexión serie privada sin compartir por MCP | `channelterm serial COM8 --private --baud 115200` |
| Observar eventos estructurados de la Session | `channelterm events SER-1` |
| Abrir el menú guiado de transferencia en el attachment compartido actual | Pulsa `Ctrl+]` y después `3 Enter` |
| Enviar o recibir mediante una Session compartida | `channelterm file send firmware.bin --session SER-1` o `channelterm file receive /tmp/log.txt ./log.txt --session SER-1` |

Durante el uso normal del terminal, fuera de una transferencia o del control del depurador:

```text
Ctrl+C      Enviar 0x03 al terminal remoto
Ctrl+] q Enter    Salir de este CLI; también se detiene cualquier Host temporal que le pertenezca
Ctrl+] ? Enter    Mostrar la ayuda local de secuencias de escape
```

En `cterm serial list`, escribe `1n=Bench` para dar un nombre al primer dispositivo. Revisa el punto de conexión y confirma para guardar el perfil y el Channel incluso si el Host está desconectado. Los perfiles SSH usan el mismo campo de nombre.

Consulte la [referencia CLI](docs/reference/cli.md#attach) para todos los controles locales y el [flujo MCP](docs/getting-started/mcp-server.md) para configurar clientes y dar acceso al agente a las Sessions abiertas por el operador.

Supervisa las llamadas de agentes registrados con `channelterm agent activity --watch` en otro terminal o desde **Ver > Actividad de agentes** en la aplicación de escritorio. Ambas vistas consultan el mismo Host. [Supervisar la actividad de agentes](docs/getting-started/mcp-server.md#monitor-agent-activity).

Para obtener una guía de flujo reutilizable, instala el
[Agent Skill `cterm-serial-debug`](docs/getting-started/mcp-server.md#install-the-bundled-agent-skill)
incluido en un cliente compatible con Agent Skills. `channelterm init --mcp` configura clientes
MCP, pero no instala el Skill.

El Host HTTP exige credenciales Bearer registradas y escucha solo en loopback de forma predeterminada. Los clientes CLI/Electron locales usan una credencial de administración separada; los clientes de IA usan credenciales independientes con permisos de escritura explícitos. También puede [escuchar en una LAN de confianza](docs/getting-started/mcp-server.md#listen-on-a-lan). Los clientes remotos envían su propia credencial en `Authorization`. No expongas el endpoint sin TLS y controles de acceso de red adicionales.

<a id="ejemplos-de-flujos"></a>
<a id="depuración-de-linux-embebido"></a>
<a id="la-ia-opera-y-la-persona-observa"></a>
<a id="la-persona-interviene"></a>

## Un terminal compartido en la práctica

Para este ejemplo, habilita la escritura del agente en el Host y concédele el permiso `exec` en el registro verificado del terminal.

En el Host que ejecutará la operación, abra la Master Valve, compruebe la Channel Valve y autorice `terminal.exec` para este Agent y este registro con `channelterm collab start`. Todos los clientes que usan la misma credencial del Agent comparten la autorización. Reiniciar el Host la finaliza. [Guía de la CLI](docs/reference/cli.md#approve-an-agent-on-a-terminal).

Este ejemplo requiere un cliente que envíe los metadatos de control del terminal. Un cliente MCP estándar que solo envíe el destino y el comando aún no puede ejecutar `terminal_exec`.

Una CLI conectada muestra un comando del agente como un bloque local de actividad `AI`. `terminal_exec` evita que el comando entre en el historial de un prompt Bash inactivo. Las líneas siguientes siguen siendo la salida sin procesar del dispositivo, y la persona puede volver a escribir cuando se libera la breve concesión del comando:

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

La salida exacta depende del dispositivo conectado. El bloque `AI` es una presentación local derivada de eventos estructurados de Session; no se inserta en el flujo de bytes del dispositivo ni en la salida de terminal almacenada. Las teclas sin procesar y los programas interactivos siguen usando `terminal_write` y conservan el comportamiento normal del historial del dispositivo.

## Shell SSH compartida

Conéctate con una clave privada autorizada (las claves cifradas solicitan una frase de contraseña) o introduce tu contraseña cuando se solicite
(ninguna se guarda). Para un servidor desconocido, verifica la huella mostrada y escribe `yes` para
guardar su clave pública en `~/.ssh/known_hosts`; las claves cambiadas se rechazan.
Las solicitudes requieren un terminal interactivo:

```bash
# Terminal 1: abrir la shell y ejecutar uname -a en ella.
channelterm ssh user@192.168.1.50

# Terminal 2: observar y usar la misma shell.
channelterm attach SSH-1

# En una tercera terminal, abre otra conexión SSH en el mismo Host.
channelterm ssh user@192.168.1.51 --shared
```

Mantén activo el primer comando: al salir se cierran este Host y sus Sessions. El puerto local predeterminado debe estar libre; usa `--listen` y el endpoint de attach mostrado para otro Host. El [flujo SSH](docs/getting-started/ssh-terminal.md) explica las rutas de claves, la verificación del servidor, los puertos y las limitaciones actuales.

## Archivos mediante SSH

Usa SFTP para transferir y gestionar archivos remotos, o SCP clásico con servidores POSIX compatibles:

```bash
channelterm sftp user@192.168.1.50 ls /tmp
channelterm sftp user@192.168.1.50 put ./firmware.bin /tmp/firmware.bin
channelterm sftp user@192.168.1.50 get /tmp/log.txt ./log.txt
channelterm scp user@192.168.1.50 put ./release /tmp/release --recursive
```

La GUI Electron muestra el progreso y permite cancelar SFTP/SCP desde las acciones de envío y
recepción de una Session SSH abierta. Para reanudar un único archivo SFTP, activa la opción de
reanudación o repite el comando con `--resume`; se verifican el prefijo existente y el archivo
completo. SCP y los directorios no admiten reanudación. Consulta el
[flujo de archivos SSH](docs/getting-started/file-transfer.md#electron-sftpscp-progress-and-resume).

Estos comandos usan la misma autenticación por clave/contraseña y verificación del servidor que SSH,
con una conexión independiente de las Sessions de terminal. Reemplazar archivos requiere
`--overwrite`. Consulta [transferencia de archivos](docs/getting-started/file-transfer.md#sftp-and-scp-over-ssh)
para las reglas de directorios, cancelación y límites.

Las transferencias mediante Sessions de terminal compartidas usan un pequeño protocolo de shell Linux.
Las conexiones SSH dedicadas a archivos usan SFTP o SCP clásico.

<a id="ia-archivos-y-controles-locales"></a>

## Archivos mediante una Session compartida

La misma Session serie compartida también puede transferir archivos normales y directorios sin un cliente de IA ni un agente de transferencia instalado por separado en la placa. En un `attach` compartido activo, pulsa `Ctrl+]` y luego `3 Enter` para abrir el menú guiado de envío/recepción. Los directorios usan tar estándar y bloques con confirmación que facilitan la cancelación. Las mismas operaciones están disponibles como comandos:

```bash
channelterm file send firmware.bin --session SER-1
channelterm file receive /tmp/log.txt ./log.txt --session SER-1
channelterm file send ./build/release /tmp/release --session SER-1
channelterm file receive /var/log/myapp ./myapp --session SER-1
```

Las transferencias requieren una shell Linux inactiva y las herramientas del [flujo de transferencia](docs/getting-started/file-transfer.md). Verifican SHA-256 y eligen un nombre nuevo en lugar de sobrescribir un destino existente. Durante una transferencia, `Ctrl+C` en una conexión compartida pide confirmar la cancelación; las demás escrituras siguen bloqueadas hasta que la limpieza libera la concesión.

Las transferencias de archivos de GUI y CLI usan Base64 de forma predeterminada y requieren `base64` y `tr` en el dispositivo.
Use `--wire raw` solo en enlaces compatibles de 8 bits sin XON/XOFF; el contenido del archivo no cambia.

La reanudación opcional admite archivos y carpetas en ambas direcciones, incluso después de reiniciar la GUI o el Host. Activa el punto de control en la GUI o usa `--resumable` y luego `file resume JOB_ID --session SESSION`. Consulta el [flujo de reanudación](docs/getting-started/file-transfer.md#manual-resume-for-serial-files-and-directories) para las instantáneas, la verificación y la publicación incierta.

Los clientes de IA pueden usar una única herramienta MCP, `file_transfer`, para transferir archivos
del Host, selecciones múltiples, directorios y archivos TAR/gzip opcionales por puerto serie o SSH.
Configure un directorio de transferencia dedicado en el Host y autorice el destino, el protocolo y la dirección para ese cliente. Consulte el
[flujo de transferencia](docs/getting-started/file-transfer.md#managed-mcp-transfers).
Con una autorización específica para la Session, el agente puede usar la conexión SSH existente para SCP o SFTP sin recibir credenciales.

<a id="gdb-debugging"></a>

## Depuración remota con GDB

Elija cómo llega el depurador al programa Linux. Cada opción requiere herramientas compatibles con el destino y símbolos correspondientes.

| Opción | Conexión GDB | Consola / Session durante la depuración |
| --- | --- | --- |
| [Puente serie](#gdb-serial-bridge) | GDB de la estación → ChannelTerm → puerto serie de la placa; ejemplo Windows + WSL2 abajo | Reservada para GDB hasta restaurarla |
| [Consola serie + TCP](#gdb-serial-tcp) | GDB de la estación → red de la placa; WSL2, Linux, Windows o macOS con GDB compatible | Disponible para shell/registros independientes |
| [GDB/MI administrado](docs/getting-started/gdb-debugging.md#managed-native-linux-prerequisites) | MCP controla GDB; Host, shell, herramientas y ELF en un mismo Linux nativo. Operador local o administrador humano sin delegación. El Host y la shell se ejecutan sin root. Los permisos por objetivo para agentes aún no están disponibles. | Session seleccionada reservada durante la depuración |

<a id="gdb-serial-bridge"></a>

### Puente GDB serie: Windows + WSL2

**Windows conecta el puerto serie; WSL2 ejecuta GDB; la IA coordina la depuración remota.** El Host de ChannelTerm en Windows mantiene abiertos el puerto COM y la Session compartida. Un GDB compatible con el destino en WSL2 se conecta al gdbserver Linux de la placa mediante el auxiliar Linux `channelterm rsp-client` y el puente TLS/TCP autenticado.

**Control y observación**

```mermaid
flowchart TB
    AI["Cliente IA"]
    Human["Terminal humano"]
    Host["Windows<br/>ChannelTerm Host"]
    GDB["WSL2 / Linux<br/>GDB compatible<br/>con el destino"]
    AI -->|"MCP:<br/>preparar y gestionar"| Host
    AI -->|"Herramienta de procesos:<br/>comandos GDB"| GDB
    Human ---|"attach / informes IA"| Host
```

**Ruta de datos RSP**

```mermaid
flowchart TB
    GDB["WSL2 / Linux<br/>GDB compatible<br/>con el destino"]
    Helper["Linux channelterm<br/>rsp-client"]
    Host["Windows ChannelTerm Host<br/>Puerto COM"]
    Board["Placa Linux<br/>gdbserver"]
    GDB <--> Helper
    Helper <-->|"TLS/TCP"| Host
    Host <-->|"RSP serie"| Board
```

Conserve el controlador serie Windows y el toolchain Linux: el dispositivo serie permanece en Windows y la placa no necesita un puerto GDB de red.

1. En Windows, configure el cliente de IA con `channelterm init --mcp` (HTTP) y conecte la placa, por ejemplo con `channelterm serial COM8 --baud 115200`. Use sus parámetros serie confirmados y mantenga en ejecución el Host propietario.
2. Siga los [pasos de preparación](docs/getting-started/gdb-debugging.md#prepare-and-open): guarde el estado TTY, prepare un `gdbserver --once stdio` compatible en la placa y llame a `debug_bridge_start` mediante MCP. La IA también necesita una herramienta de ejecución de procesos para ejecutar GDB en WSL2.
3. En WSL2, use ChannelTerm Linux, GDB compatible con el destino y el ELF correspondiente. Guarde el descriptor privado como `bridge.json` en el sistema de archivos WSL (`chmod 600`). La [guía WSL2](docs/getting-started/gdb-debugging.md#connect-independent-gdb-from-wsl2) explica red y rutas. Sustituya la ruta del archivo:

```text
(gdb) target remote | channelterm rsp-client --connection /home/EXAMPLE/private/bridge.json
(gdb) break main
(gdb) continue
(gdb) next
(gdb) backtrace
(gdb) detach
```

4. En Windows, use `channelterm debug list` o `channelterm debug list --json` para consultar puertos y estados. Tras GDB detach, confirme que la placa haya vuelto a la shell y llame a `debug_bridge_restore` con el estado TTY guardado para volver a usar el terminal compartido.

En este puente serie, la IA puede publicar comandos reales y observaciones mediante `debug_bridge_report` para seguirlos en el terminal conectado. Las entradas se identifican como informes de IA, no como un registro automático completo de GDB.

<a id="gdb-serial-tcp"></a>

### Consola serie compartida + GDB por Ethernet

La consola serie sigue disponible para registros y trabajo de shell compartidos mientras GDB utiliza la red. El Host serie y GDB pueden estar en el mismo equipo o en equipos distintos; los controladores y el toolchain de destino se eligen por separado.

```mermaid
flowchart TB
    AI["Cliente IA"]
    Human["Terminal humano"]
    Host["ChannelTerm Host"]
    GDB["GDB de la estación de trabajo<br/>WSL2 / Linux<br/>Windows / macOS"]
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

Mantenga gdbserver ejecutándose independientemente de la shell serie interactiva si desea seguir enviando comandos a esta. Cargue el ELF correspondiente en GDB y conecte por una red restringida como se muestra abajo (sustituya `TARGET_IP` y el puerto). Consulte el [flujo consola serie + TCP](docs/getting-started/gdb-debugging.md#shared-serial-console-with-tcp-gdb) para inicio del destino, entrada/salida y túneles SSH.

```text
(gdb) target remote TARGET_IP:2345
```

Esta ruta TCP conecta directamente con gdbserver, sin `rsp-client` ni `debug_bridge_*`. Personas e IA ven la actividad serie compartida; los comandos y resultados de GDB externo permanecen en la salida del depurador y no se reflejan automáticamente en el terminal serie.

CI comprueba GDB/MI administrado y el puente externo con GDB/gdbserver reales en PTY Linux. Consulte el [flujo completo](docs/getting-started/gdb-debugging.md) para configuración, compatibilidad, alternativas SSH y recuperación.

## Cómo funciona

```text
Human CLI -----+
               +--> Session Host --> Session <--> Channel <--> Serial / SSH endpoint
AI via MCP ----+                         |
                                        +-- retained output, activity, events
                                        `-- serialized writes
```

El Session Host posee las conexiones y administra la vida de las Sessions. Un Serial o SSH Transport establece un Channel independiente del protocolo; la Session lee ese Channel, conserva una cantidad limitada de salida, actividad y eventos en memoria y serializa las escrituras. Los adaptadores CLI y MCP reutilizan el mismo comportamiento del Core. La presentación, como el resaltado y el bloque de actividad `AI`, queda fuera de los datos de terminal almacenados.

Cada lector tiene cursores independientes. Las escrituras en bruto se serializan, pero no coordinan el significado de los comandos de shell. Las concesiones de la aplicación bloquean temporalmente a otros escritores durante comandos, transferencias y depuración. Consulte [Sessions compartidas](docs/getting-started/shared-session.md) para propiedad y concurrencia.

Las referencias compartidas como `SER-1` solo son válidas dentro del proceso Host propietario. Detener ese Host cierra sus Sessions. Una conexión CLI adicional puede salir de forma independiente, pero salir de la conexión que posee un Host temporal o del comando SSH propietario también cierra sus Sessions. Consulte la [descripción de la arquitectura](docs/architecture/overview.md) para los límites entre capas.

## Configuración

`config.toml` guarda los valores predeterminados del usuario. Los perfiles serie y SSH se guardan en `connections/serial.toml` y `connections/ssh.toml`, junto al archivo de configuración seleccionado. `state.json` guarda las identidades de dispositivos administradas. `http-host.json` selecciona el registro de clientes HTTP independientes mediante un ID público del Host. Los tokens de cliente son secretos: no los compartas ni los incluyas en commits.

```powershell
# Guardar y reutilizar un perfil serie.
channelterm serial COM8 --baud 115200 --save board
channelterm serial --profile board

# Usar otro config.toml para esta operación.
channelterm config --config ./channelterm.toml serial list
```

[Perfiles serie](docs/getting-started/serial-profiles.md) · [referencia de configuración](docs/reference/configuration.md)

## Documentación

- [Índice de documentación](docs/README.md)
- [Prototipo GUI Electron y desarrollo](docs/development/electron-gui.md) — El Host local predeterminado se conecta o inicia automáticamente; cree sesiones serie y SSH directamente en la GUI. Explore directorios del dispositivo y transfiera archivos/carpetas por serie en ambas direcciones con progreso en la GUI. Abra varias ventanas y pestañas de terminal, y mueva una pestaña a una nueva ventana sin cerrar su sesión compartida. Reordene las pestañas y muestre dos vistas de terminal en paralelo o apiladas, con cursores de salida independientes.

Abra **AI Integration** para registrar un agente, revisar su configuración MCP o confirmar una reparación para la identidad seleccionada. [Configuración y reparación](docs/getting-started/mcp-server.md#desktop-client-setup-and-repair).

Los [paquetes de escritorio](docs/development/electron-gui.md#local-desktop-packages) locales sin firmar incluyen Electron y auxiliares Host/CLI compatibles; el usuario no necesita Node ni Go. Hay comprobaciones para ZIP e instaladores por usuario de Windows x64. Los demás destinos nativos y los dispositivos reales aún requieren validación. La firma y la publicación del escritorio no están configuradas.

Por defecto, los Hosts HTTP liberan las Sessions sin uso y se cierran al quedar inactivos. La configuración del Host permite mantener MCP en segundo plano. [política de inactividad y migración](docs/reference/configuration.md#host-idle-policy)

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

Las conexiones serie y las shells SSH PTY son Transports implementados; también están disponibles clientes dedicados de archivos SFTP y SCP tradicional. SSH exec arbitrario y Telnet siguen siendo direcciones futuras, no funciones implementadas ni compromisos de lanzamiento.

ChannelTerm no implementa actualmente JTAG/OpenOCD, dispositivos serie virtuales, una IA integrada ni orquestación de múltiples agentes.

## Licencia

ChannelTerm se distribuye bajo la [licencia Apache 2.0](LICENSE).
