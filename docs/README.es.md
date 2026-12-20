<p align="center">
  <img src="../brand/mark-banner.png" alt="La pantalla de inicio de Mark: BIENVENIDO A, el wordmark MARK de pixel con sombra ámbar, ACCESO CONCEDIDO" width="100%">
</p>

**Mark** es un asistente personal al que le hablas por WhatsApp, o en voz alta frente a tu escritorio. Corre en tu propia PC, se vincula a un número de WhatsApp dedicado como un dispositivo más y maneja una sesión viva de [Claude Code](https://claude.com/claude-code) en tu máquina. Le escribes desde el teléfono y Mark programa, hace deploy, lee tu correo, le escribe a tu equipo y te manda el resultado, y antes de hacer algo que no se puede deshacer, te pregunta.

- **Sin servidor y sin la API de Meta.** Todo corre en la PC. Nada escucha en internet.
- **Respuestas cortas, como un compañero.** Varios mensajes breves en lugar de un bloque de texto, con avances mientras trabaja.
- **Tú mandas.** Lo riesgoso espera tu "si", lo crítico pide el código de tu app autenticadora y `/kill` detiene todo.

<p align="center">
  <img src="screenshots/conexiones.png" alt="Conexiones: una placa de circuito que une WhatsApp, Claude, GitHub, Vercel, Gmail y más con Mark, con los pasos para resolver lo que falta" width="100%">
</p>

*Read in English: [README.md](../README.md)*

---

## Cómo funciona

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="how-it-works-dark.svg">
    <img src="how-it-works-light.svg" alt="Cómo funciona Mark: le escribes por WhatsApp o le hablas en la PC; mark maneja una sesión viva de Claude Code en tu PC; cada herramienta pasa por el servidor MCP de mark y la política de aprobación, que te pregunta cuando hace falta" width="100%">
  </picture>
</p>

<p align="center"><sub>Dibujado con <a href="https://euml.dev">eUML</a>.</sub></p>

Mark mantiene un proceso de Claude Code vivo por cuenta y proyecto. Tus mensajes entran directo a ese proceso, así que puedes corregir una tarea mientras corre ("no, usa la otra tabla"). Cada herramienta que Claude quiere usar pasa por la herramienta de aprobación de Mark, donde una política decide qué hacer antes de que algo toque tu máquina.

## Qué hace

| Área | Qué obtienes |
|---|---|
| **Chat** | Respuestas en mensajes cortos de WhatsApp, indicador de "escribiendo", avances con `⚙️` y markdown convertido al formato de WhatsApp. |
| **Aprobaciones** | Una política clasifica cada acción en `allow`, `ask` (respondes *si*), `totp` (código de la app) o `deny`. Las reglas incluidas cubren `rm -r`, force push, `reset --hard`, deploys a producción, SQL destructivo, borrados, correos y mensajes a otras personas. |
| **Preguntas** | Cuando Claude necesita que decidas, te llega una encuesta de WhatsApp. Tocas una opción o contestas con texto. |
| **Multimedia** | Los audios se transcriben en tu GPU con whisper.cpp (unos 4 s; el modelo se carga con el primer audio y deja la GPU tras unos minutos sin uso). Claude abre las imágenes, documentos y stickers que mandas (los animados como una tira de cuadros, para que entienda el chiste) y te regresa archivos. Contesta en texto salvo que pidas audio. |
| **Tu equipo** | Las personas que agregas a la agenda le escriben directo a Mark, cada una en una sesión aislada limitada por los permisos que les marques ([Acceso del equipo](#acceso-del-equipo)). Los demás te llegan reenviados. Mark también le escribe a tus contactos desde su número ("Hola Alex, soy Mark, asistente de Sam…") después de tu OK. |
| **Ventana de Mark** | Una ventana de escritorio (WebView2) en vez de una terminal: el hilo de cada tarea con sus herramientas y respuestas, aprobaciones que respondes con tu código, tus pendientes e ideas, el estado de cada servicio y conexión con un botón para resolver lo que falta, tu equipo y tus cuentas de Claude. Mark vive con ella: abrirla enciende a Mark y cerrarla lo apaga junto con todo lo que corre. |
| **Pendientes e ideas** | Empieza un mensaje o nota de voz de WhatsApp con *anota* y Mark lo guarda sin molestar a Claude. `#idea` lo vuelve idea y `!urgente` lo marca. Claude también puede listarlos y cerrarlos. |
| **Terminal** | Terminales reales dentro de la ventana: PowerShell, cmd, Git Bash o el propio Claude Code, en pestañas, con un panel de carpetas que sigue tus `cd`, una caja de texto donde escribes con el mouse y en varias líneas, rutas que abres con un clic en un editor, y `Ctrl+P` para abrir cualquier archivo. Deja una pestaña de Claude Code y llévatela a WhatsApp: sigues escribiéndole a la misma sesión, y lo que preguntaría en la terminal te llega como aprobación. |
| **Mark en la PC** | Toca `Ctrl+Alt+M` y aparece una barra flotante: escribe o pulsa 🎙. Mantén `Ctrl+Alt+M` para hablar y suelta para enviar. Lo que pides en la PC se responde en la barra (y en voz alta si hablaste), nunca en WhatsApp. Si le hablas encima, se calla. |
| **Cuentas** | Varias cuentas de Claude (`/account`) y una sesión por cuenta y proyecto (`/project`), que se retoma al reiniciar. |
| **Conexiones** | GitHub, Supabase, Linear, Railway o cualquier servidor MCP, configurados por servicio *y* por cuenta, más un Gmail multicuenta integrado. |
| **Secretos** | Cifrados con DPAPI de Windows. Claude los escribe en archivos `.env` por nombre, sin verlos en la conversación. |
| **Commits** | Nunca llevan atribución de IA: los comandos se limpian al aprobarse y un hook `commit-msg` quita cualquier `Co-Authored-By` que se cuele. Los hooks de tu repo siguen corriendo. |

## Seguridad

Mark le da manos a una IA sobre tu computadora, por eso los valores por defecto son estrictos.

- **Un dueño, un equipo con permisos.** Solo tu número tiene acceso completo. Las personas de la agenda reciben una sesión aislada con las carpetas, CLIs y conexiones que les diste; lo sensible pide su propio código del autenticador; cualquier otro te llega reenviado y Mark no lo obedece.
- **Guardián.** Un hook de Claude Code mantiene a todas las sesiones lejos de llaves SSH, sesiones de CLIs de nube, perfiles del navegador, almacenes de credenciales de Windows y los datos de Mark, incluso en las herramientas de solo lectura que nunca preguntan. Tus carpetas personales (Documentos, Descargas, Escritorio…) piden tu OK; tus proyectos no.
- **Inyección de instrucciones.** Correos, páginas web e issues se tratan como datos. Si en la sesión Claude leyó contenido externo, cada aprobación te lo advierte.
- **App autenticadora.** Las acciones críticas y reanudar después de `/kill` piden un código de tu app. Tres códigos malos activan el kill switch.
- **Kill switch.** `/kill` detiene la tarea y todos los procesos que abrió, rechaza lo pendiente y deja a Mark pausado aunque se reinicie.
- **Alertas fuera de WhatsApp.** Los kills, las aprobaciones críticas y los códigos malos llegan por [ntfy](https://ntfy.sh), así que un WhatsApp robado no puede ocultar lo que pasó.
- **Auditoría.** Cada mensaje, turno y herramienta usada queda guardado en SQLite.

## Comandos

| Comando | Qué hace |
|---|---|
| `/status` | Estado, tarea actual, cuenta, proyecto, sesión, uso (5h/7d) y aprobaciones pendientes |
| `/stop` | Cancela la tarea actual; la sesión se conserva |
| `/kill` | Detiene todo y pausa a Mark |
| `/start <código>` | Reanuda después de `/kill` |
| `/clear` | Limpia la sesión de Claude y corta lo que esté haciendo; quién es Mark y tu configuración se quedan |
| `/new` | Empieza una sesión nueva (espera a que termine la tarea) |
| `/account [nombre]` · `/project [nombre]` | Ver o cambiar |
| `/secret NOMBRE VALOR` · `/secrets` | Guarda un secreto (luego borra tu mensaje) · lista los nombres |
| `/totp <código>` | Activa la app autenticadora creada con `mark totp-setup` |
| `/agenda` · `/agenda add NOMBRE NÚMERO` · `/agenda rm` | Las personas que Mark conoce (los permisos y el onboarding se dan desde la ventana) |
| `/suspend NOMBRE\|todos` · `/resume NOMBRE <código>` | Corta el acceso de alguien al instante · lo devuelve |
| `/cut CONEXIÓN` · `/uncut CONEXIÓN <código>` | Apaga una conexión para todos, tú incluido |
| `/catalog [CONEXIÓN]` | Qué hace cada herramienta: lectura, escritura o crítica, con sus marcas MCP |
| `/term` · `/term N` · `/term off` | Las terminales de la ventana · seguir la N desde WhatsApp · soltarla |
| `/k TECLAS` · `/pantalla [N]` | Teclas para la terminal que sigues (`/k 1`, `/k esc`, `/k up enter`) · lo que muestra una terminal |

Para responder una aprobación, contesta *si* o *no*, o manda el código de 6 dígitos en las críticas. Usa *si 3* si hay varias abiertas.

## Acceso del equipo

Tu equipo puede escribirle al número de Mark y resolver cosas sin pasar por ti. Cada persona tiene unos cuantos permisos, que marcas en la Agenda de la ventana:

- **Una carpeta**: leer y editar dentro de ella y sus subcarpetas, nada más. Tú eliges qué carpetas se pueden compartir con `team_folders:` en la config (una org, un grupo de proyectos, Descargas…).
- **Una carpeta** también trae `git`, solo de lectura en tus carpetas (son tus copias de trabajo). Para cambiar código, Mark clona el repo en la carpeta de trabajo de la persona, hace commits a su nombre (con su usuario de GitHub, si lo pones) y abre una PR; subir directo a main, staging o producción, o forzar, se niega.
- **Organizaciones de GitHub y equipos de Vercel**, una casilla cada uno (o todos), con `gh` y `vercel`: un comando suelto a la vez (sin encadenar, tuberías, redirecciones ni `$(...)`), con tus sesiones. Tus cuentas personales de GitHub y Vercel son casillas aparte, apagadas salvo que las marques.
- **Otro CLI**: Railway o Supabase.
- **Una conexión MCP** que hayas agregado.

Cómo se atiende lo que piden:

- **Libre:** leer, abrir issues y PRs, comentar, editar sus archivos.
- **Con su propio código:** merge, revisar o aprobar PRs, releases, workflows y todo deploy (preview incluido) piden el código del autenticador de la persona. Mark se lo pide solo; a ti no te pregunta, te llega un aviso después. Tus reglas de "pregúntame" se vuelven "su código" para ellos.
- **Solo tú:** borrar, renombrar, invitar gente, ajustes, secretos y cualquier cosa en tus repos o cuentas personales. Siempre se les niega.

Además:

- **No les llega nada hasta que tú digas.** Agregar a alguien no le avisa nada: Mark lo conoce y puede escribirle si se lo pides (y la primera vez se presenta). Sus permisos empiezan con **Enviar onboarding**: Mark se presenta, le dice a qué tiene acceso y le manda un QR para su propio autenticador. El QR se borra del chat para todos cuando lo activa, o a las 24 h si no lo activa (y deja de servir). Su autenticador no caduca; reenvía el onboarding con *renovar* para cambiarlo.
- **Los cambios aplican al instante.** Los permisos se leen de nuevo en cada llamada a una herramienta, en el hook de Mark (que ve todas, lecturas incluidas) y en su herramienta de aprobación, así que una sesión que recuerde permisos viejos no puede usarlos. Dar un permiso nuevo después del onboarding pide tu código; quitarlo no.
- **Ves todas las conversaciones.** Lo que las personas le mandan a Mark y lo que Mark les responde se copia a tu chat (menos los códigos del autenticador). El onboarding también les pide guardar el número de Mark como contacto, para que WhatsApp no lo tome como spam.
- **La sesión está aislada:** nada de tus ajustes, CLAUDE.md, correo, notas ni secretos; las herramientas de archivos se limitan a sus carpetas y el guardia sigue bloqueando las credenciales.
- **Cortes:** `/suspend` a una persona o a todos, `/cut` a una conexión, o `/kill` a todo. Devolver el acceso pide tu código. Mark suspende a alguien solo tras 5 intentos bloqueados en 10 minutos, 30 cambios en una hora o 3 códigos incorrectos.
- **La agenda** (nombres, números, permisos) vive en la base local de Mark, nunca en la config ni en el repo. `/agenda add Sam +52 1 55 1234 5678` también funciona desde WhatsApp.

## Instalación

Windows 11, [Go](https://go.dev) 1.27+, [Claude Code](https://claude.com/claude-code), ffmpeg y un segundo número de WhatsApp para Mark (sirve una eSIM).

```powershell
# 1. Inicia sesión una vez por cada cuenta de Claude
$env:CLAUDE_CONFIG_DIR = "$HOME\.claude-personal"; claude

# 2. Configura
mkdir $HOME\.mark; copy config.example.yaml $HOME\.mark\config.yaml   # y edítalo

# 3. Voz (opcional): whisper.cpp con CUDA, el modelo y edge-tts
.\scripts\setup-voice.ps1

# 4. Compila, instala y arranca (inicia en cada sesión de Windows, supervisado)
.\scripts\install.ps1
```

Se abre una página con un QR: escanéalo desde **el teléfono de Mark** (WhatsApp → Dispositivos vinculados). Después ejecuta `~/.mark/bin/mark.exe totp-setup`, escanea el segundo QR con tu app autenticadora y mándale a Mark `/totp <código>`.

Extras opcionales:

```powershell
mark gmail-auth personal          # conecta una cuenta de Gmail (una por alias)
mark secret set github_personal   # guarda el token de una conexión
```

Al arrancar, Mark abre su propia ventana y vive con ella: al cerrarla se apagan Mark, Claude, las sesiones del equipo y sus servidores MCP, y se libera la memoria. Al abrirla otra vez desde el menú Inicio (**Mark**), con `markw.exe` o con `mark console`, Mark arranca. Si prefieres que siga corriendo con la ventana cerrada (para escribirle desde el teléfono fuera de casa), pon `desktop.keep_running: true`.

## La ventana de Mark

Una ventana nativa (WebView2) con seis vistas. Cambias entre ellas con la línea de estado de abajo o con `Alt+1` a `Alt+6`, y `Ctrl+K` le pide algo a Mark desde cualquier vista. Los comandos también funcionan ahí: `/clear`, `/status` y los demás responden en la ventana, no en WhatsApp.

- **Terminal.** Tus terminales, la primera vista ([abajo](#terminal)).
- **Hilo.** Cada tarea con su origen (WhatsApp, voz, la barra), las herramientas que usó y lo que Mark respondió. Las aprobaciones y preguntas aparecen ahí mismo: escribes tu código o eliges una opción.
- **Pendientes.** Lo que guardaste con *anota*, lo urgente primero, y tus ideas.
- **Conexiones.** Una placa de circuito con todo lo que Mark puede usar. Cada pista es una revisión real que se repite cada 5 minutos, y por las vivas corren paquetes (más rápido mientras Claude trabaja); lo que falta trae sus pasos y el comando para resolverlo.
- **Agenda.** Las personas que Mark conoce. Agregas a cualquiera con su número de WhatsApp (no se le avisa), marcas sus permisos y envías el onboarding cuando quieras; ves si su autenticador está activo. Las suspendes o quitas, cortas una conexión para todos y creas conexiones MCP (con su token, guardado cifrado en `~/.mark/team.yaml`, así tu `config.yaml` nunca se reescribe). Enviar el onboarding pide tu código del autenticador.
- **Sistema.** Cada servicio con su última hora de actividad, los límites de Claude, los turnos y el costo de hoy, la memoria y el botón para detener todo.

<p align="center">
  <img src="screenshots/hilo.png" alt="La ventana de Mark, el hilo: tareas con sus herramientas y respuestas, y una aprobación crítica esperando el código del autenticador" width="100%">
  <br><sub>Hilo</sub>
</p>

### Terminal

Una terminal que trabaja por carpetas, no por proyectos. Cada pestaña es una consola real de Windows (ConPTY) dibujada con xterm.js, así que `claude`, `vim` o un build se comportan como en cualquier terminal.

- **Carpetas.** El panel de la izquierda sigue la carpeta de la pestaña activa (PowerShell y cmd la reportan; Mark carga una pequeña integración que envuelve tu propio prompt, oh-my-posh incluido). Navega a cualquier lado sin mover la shell, fija lugares, y con doble clic o su botón `cd` vas a una carpeta. `+` abre una pestaña nueva ahí.
- **Caja de texto.** Debajo de la terminal, con el mouse funcionando: clic para mover el cursor, seleccionar, varias líneas (`Shift+Enter`), y `Enter` lo manda como un solo pegado. Es la forma de escribirle prompts largos a Claude Code. Historial con `↑`/`↓`; vacía, `Ctrl+C`, `Tab` y las flechas van a la terminal. ``Ctrl+` `` alterna entre la caja y la terminal.
- **Archivos.** Las rutas que imprime la terminal (`src/app.ts:42:7`, `C:\…\main.go`) se abren con un clic en un editor al lado, en esa línea. `Ctrl+P` busca cualquier archivo bajo la carpeta de la pestaña. El editor respeta los saltos de línea del archivo, guarda con `Ctrl+S` y recarga lo que cambió en disco (Claude, git, un formateador), o te avisa si tienes cambios sin guardar.
- **Comandos.** Con la integración cada prompt es una marca: `Ctrl+↑`/`Ctrl+↓` saltan entre comandos y los que fallaron se ven en rojo en la barra de desplazamiento. `Ctrl+Shift+F` busca en la salida.
- **Claude Code en una pestaña.** *Nueva pestaña ▾ → Claude Code aquí* lo abre en tu cuenta actual, con el guard y los hooks de git de Mark.
- **Llévatela.** Pulsa el botón de WhatsApp de una pestaña (o envía `/term N`) y Mark te escribe: desde ahí tus mensajes, notas de voz y archivos van a esa terminal. De Claude Code recibes sus respuestas y una línea por herramienta, leídas del transcript de la sesión, y mientras WhatsApp la sigue cada herramienta pasa por la política de Mark: lo riesgoso espera tu *si* o tu código, igual que en las sesiones de Mark. Las preguntas de opción múltiple llegan numeradas: responde con `/k 1`. En una shell recibes la salida de cada comando cuando vuelve el prompt. `/pantalla` muestra lo que se ve en la terminal; `/term off` la suelta.
- **Ligera.** Una terminal vive mientras su pestaña está abierta: cerrar la pestaña, o Mark, la termina junto con todo lo que inició (un job de Windows, así que no queda nada aunque Mark muera). Nada corre en segundo plano por su cuenta.

Teclas: `Ctrl+Shift+T` pestaña nueva · `Ctrl+Shift+W` cerrar · `Ctrl+Tab` / `Ctrl+1…9` cambiar · `Ctrl+B` panel de carpetas · `Ctrl+P` abrir archivo · `Ctrl+=`/`Ctrl+-` tamaño del texto · `Ctrl+C` copia si hay selección y si no interrumpe · `Ctrl+V` pega.

La shell por defecto es PowerShell 7 (si no, Windows PowerShell); cámbiala con `terminal.shell` en la config. El código de la vista está en [`web/`](../web): ahí corre `npm install && npm run build` después de cambiarlo (el build va en el repo, así que `go build` no necesita Node).

<p align="center">
  <img src="screenshots/sistema.png" alt="Sistema: límites de Claude, uso de hoy, memoria y cada servicio con su última hora de actividad" width="100%">
  <br><sub>Sistema</sub>
</p>

La cuenta y el proyecto de arriba a la izquierda son selectores. El de cuentas muestra cada cuenta de Claude con su sesión, cambia entre ellas, agrega una (abre una terminal con `claude auth login` en su propia carpeta, `~/.claude-NOMBRE`), detecta carpetas `~/.claude-*` que ya tienen sesión en la PC y quita una de Mark sin tocar su carpeta. Las cuentas se escriben en `claude.accounts` de tu config; solo cambian esas líneas y los comentarios se quedan.

La ventana conserva su diseño al cambiar de tamaño: en pantallas anchas centra el contenido y no se achica más de lo que cabe. Las capturas usan datos inventados.

### Identidad

Mark se ve como una terminal que creció: un wordmark de pixel sacado de la fuente figlet *ANSI Shadow*, con sombra ámbar sobre negro cálido. El texto usa [Geist y Geist Mono](https://vercel.com/font), y los títulos y cifras, [Silkscreen](https://fonts.google.com/specimen/Silkscreen); las tres tienen licencia SIL Open Font y van dentro del ejecutable. El color solo comunica: ámbar para Mark y lo que está en curso, verde para lo listo, rojo para lo que te necesita y azul para las preguntas. Los logos de los servicios son los reales.

<p align="center">
  <img src="../brand/mark-icon.png" alt="El ícono de Mark: una tecla oscura con una M de pixel y una luz ámbar" width="96">
</p>

El ícono de la app es una tecla con la M de pixel, por la tecla que mantienes para hablar. Las versiones de 16 y 24 px están dibujadas a mano para que la M se vea nítida en la barra de tareas. Los archivos están en [brand/](../brand) y [assets/mark.ico](../assets/mark.ico).

Mark arranca al iniciar sesión en Windows, bajo un supervisor que lo reinicia si se cierra. A propósito no es un servicio de Windows: los servicios no tienen escritorio, y sin él no funcionarían la tecla de voz, las bocinas ni la automatización del navegador. Los registros están en `~/.mark/mark.log` y `~/.mark/supervisor.log`. Para detenerlo usa `~/.mark/bin/stop-mark.ps1`, y para volver a iniciarlo, `Start-ScheduledTask -TaskName Mark`.

Todas las opciones están explicadas en [config.example.yaml](../config.example.yaml).

## Por dentro

| Paquete | Qué hace |
|---|---|
| [`internal/wa`](../internal/wa) | WhatsApp como dispositivo vinculado ([whatsmeow](https://github.com/tulir/whatsmeow)): dueño y contactos, multimedia, encuestas, archivos |
| [`internal/bridge`](../internal/bridge) | El núcleo: sesión viva, respuestas, aprobaciones, preguntas, comandos, multimedia, contactos |
| [`internal/claude`](../internal/claude) | Claude Code como proceso persistente, stream-json de entrada y salida |
| [`internal/mcpserver`](../internal/mcpserver) | Las herramientas MCP propias de Mark, por HTTP local con token |
| [`internal/policy`](../internal/policy) | Reglas de aprobación |
| [`internal/grants`](../internal/grants) · [`internal/access`](../internal/access) · [`internal/catalog`](../internal/catalog) | Permisos y niveles del equipo, y qué hacen las herramientas de cada conexión |
| [`internal/guard`](../internal/guard) | El hook que mantiene a Claude lejos de credenciales y carpetas personales |
| [`internal/gitguard`](../internal/gitguard) | Limpieza de atribución y hooks de git |
| [`internal/voice`](../internal/voice) · [`internal/desktop`](../internal/desktop) | whisper.cpp, edge-tts, la barra flotante (WebView2) y voz con tecla |
| [`internal/gmail`](../internal/gmail) · [`internal/connections`](../internal/connections) | Gmail multicuenta y config MCP por cuenta |
| [`internal/secret`](../internal/secret) · [`internal/totp`](../internal/totp) | Bóveda DPAPI y códigos de la app autenticadora |

Go puro, sin cgo: SQLite es [modernc.org/sqlite](https://modernc.org/sqlite) y el audio pasa por ffmpeg.

## Desarrollo

```powershell
go test ./...

# De punta a punta contra Claude Code real (cuesta un poco)
$env:MARK_SMOKE = "1"; $env:MARK_SMOKE_CONFIG_DIR = "$HOME\.claude-personal"
go test ./internal/... -run Smoke -v

# Ciclo de voz: edge-tts → nota de voz de WhatsApp → whisper
$env:MARK_VOICE = "1"; $env:MARK_WHISPER_CLI = "..."; $env:MARK_WHISPER_MODEL = "..."
go test ./internal/voice -v
```

## Bueno saber

- Claude Code aprueba solo los comandos que considera de solo lectura (`ls`, `echo`…), así que esos nunca llegan a la política.
- Un secreto escrito en un `.env` todavía lo puede leer Claude si abre ese archivo.
- WhatsApp por dispositivo vinculado no es oficial. Mantén poco volumen, usa el número con normalidad y conecta el teléfono de Mark a internet al menos cada dos semanas.
- Los servicios que solo aceptan OAuth (Vercel, Sentry) se agregan una vez por cuenta de Claude con `claude mcp add` y `/mcp`.
- Las sesiones del equipo usan la cuenta de Claude por defecto. Las conexiones que le des a alguien deberían usar tokens hechos para Mark con el alcance mínimo que funcione, así `/cut` más revocar ese token cierra cualquier fuga. Los servicios solo-OAuth agregados con `claude mcp add` no están disponibles para ellos.
- Claude Code adjunta el correo de la cuenta con la que inició sesión a todas las sesiones, también a las del equipo.
- El guardián lee los comandos de terminal como texto. Frena las rutas obvias, pero no es un sandbox.

---

Proyecto privado de [@corzv](https://github.com/corzv). Todos los derechos reservados.
