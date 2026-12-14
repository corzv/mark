<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="../brand/mark-logo-dark.png">
    <img src="../brand/mark-logo.png" alt="Mark — asistente personal // system online" width="460">
  </picture>
</p>

**Mark** es un asistente personal al que le hablas por WhatsApp, o en voz alta frente a tu escritorio. Corre en tu propia PC, se vincula a un número de WhatsApp dedicado como un dispositivo más y maneja una sesión viva de [Claude Code](https://claude.com/claude-code) en tu máquina. Le escribes desde el teléfono y Mark programa, hace deploy, lee tu correo, le escribe a tu equipo y te manda el resultado, y antes de hacer algo que no se puede deshacer, te pregunta.

- **Sin servidor y sin la API de Meta.** Todo corre en la PC. Nada escucha en internet.
- **Respuestas cortas, como un compañero.** Varios mensajes breves en lugar de un bloque de texto, con avances mientras trabaja.
- **Tú mandas.** Lo riesgoso espera tu "si", lo crítico pide el código de tu app autenticadora y `/kill` detiene todo.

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
| **Multimedia** | Los audios se transcriben en tu GPU con whisper.cpp (unos 4 s). Claude abre las imágenes, documentos y stickers que mandas (los animados como una tira de cuadros, para que entienda el chiste) y te regresa archivos. Contesta en texto salvo que pidas audio. |
| **Tu equipo** | Mark le escribe a tus contactos desde su número ("Hola Alex, soy Mark, asistente de Sam…") después de tu OK. Sus respuestas te llegan reenviadas y a Claude solo como datos no confiables. |
| **Ventana de Mark** | Una ventana de escritorio (WebView2) en vez de una terminal: el hilo de cada tarea con sus herramientas y respuestas, aprobaciones que respondes con tu código, tus pendientes e ideas, y el estado de cada servicio y conexión con un botón para resolver lo que falta. Cerrarla no detiene a Mark. |
| **Pendientes e ideas** | Empieza un mensaje o nota de voz de WhatsApp con *anota* y Mark lo guarda sin molestar a Claude. `#idea` lo vuelve idea y `!urgente` lo marca. Claude también puede listarlos y cerrarlos. |
| **Mark en la PC** | Toca `Ctrl+Alt+M` y aparece una barra flotante: escribe o pulsa 🎙. Mantén `Ctrl+Alt+M` para hablar y suelta para enviar. Lo que pides en la PC se responde en la barra (y en voz alta si hablaste), nunca en WhatsApp. Si le hablas encima, se calla. |
| **Cuentas** | Varias cuentas de Claude (`/account`) y una sesión por cuenta y proyecto (`/project`), que se retoma al reiniciar. |
| **Conexiones** | GitHub, Supabase, Linear, Railway o cualquier servidor MCP, configurados por servicio *y* por cuenta, más un Gmail multicuenta integrado. |
| **Secretos** | Cifrados con DPAPI de Windows. Claude los escribe en archivos `.env` por nombre, sin verlos en la conversación. |
| **Commits** | Nunca llevan atribución de IA: los comandos se limpian al aprobarse y un hook `commit-msg` quita cualquier `Co-Authored-By` que se cuele. Los hooks de tu repo siguen corriendo. |

## Seguridad

Mark le da manos a una IA sobre tu computadora, por eso los valores por defecto son estrictos.

- **Un solo dueño.** Solo tu número da órdenes. Si alguien más le escribe a Mark, te lo reenvía y no lo obedece.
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
| `/new` | Empieza una sesión nueva |
| `/account [nombre]` · `/project [nombre]` | Ver o cambiar |
| `/secret NOMBRE VALOR` · `/secrets` | Guarda un secreto (luego borra tu mensaje) · lista los nombres |
| `/totp <código>` | Activa la app autenticadora creada con `mark totp-setup` |

Para responder una aprobación, contesta *si* o *no*, o manda el código de 6 dígitos en las críticas. Usa *si 3* si hay varias abiertas.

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

Al arrancar, Mark abre su propia ventana: el banner, a qué está conectado y lo que le pides y lo que hace, en vivo. Ciérrala cuando quieras; Mark sigue corriendo en segundo plano. Para volver a abrirla, búscala como **Mark** en el menú Inicio o ejecuta `mark console`.

<p align="center">
  <img src="console.png" alt="La ventana de Mark: banner ASCII, estado y actividad en vivo" width="760">
</p>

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

---

Proyecto privado de [@corzv](https://github.com/corzv). Todos los derechos reservados.
