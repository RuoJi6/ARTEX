# ARTEX

Sistema autónomo de pruebas de penetración con IA (backend en Go + frontend Next.js).

[中文](README.md) | [English](README_EN.md) | **Español** | [Português](README_PT.md)

> Esta es una traducción de referencia. La documentación exhaustiva —cada opción de
> despliegue, todas las variables de entorno y el detalle del sandbox— está en
> [README_EN.md](README_EN.md). Si algo difiere, manda el inglés.

## Qué es ARTEX

ARTEX ejecuta pruebas de penetración de forma autónoma. Un planificador descompone
el objetivo en intenciones, varios workers las ejecutan con herramientas reales a
través de un proxy de grabación, y todo lo observado —hechos, activos, hallazgos—
queda en un grafo de exploración que el propio sistema consulta para decidir el
siguiente paso. Al final redacta informes por hallazgo y un resumen de la tarea.

Incluye captura de tráfico con MITM, un grafo de activos con cobertura, informes en
Markdown, y un modo sandbox en contenedor para aislar la ejecución de herramientas.

## Capturas

> Prueba la interfaz completa en la [demo en vivo](https://artex-demo-ruoji6.vercel.app/).

| Panel (resumen / consumo de tokens / actividad) | Lista de tareas |
| :---: | :---: |
| ![Panel](screenshots/dashboard.png) | ![Tareas](screenshots/tasks.png) |

| Ejecución de tarea (sesiones / llamadas a herramientas) | Grafo de exploración |
| :---: | :---: |
| ![Ejecución](screenshots/sessions.png) | ![Grafo](screenshots/graph.png) |

| Hallazgos | Activos |
| :---: | :---: |
| ![Hallazgos](screenshots/findings.png) | ![Activos](screenshots/assets.png) |

| Grafo de cobertura de activos |
| :---: |
| ![Cobertura](screenshots/assets_test.png) |

## Requisitos

- **PostgreSQL** es obligatorio.
- La exploración autónoma necesita un **LLM**: `ANTHROPIC_API_KEY` u
  `OPENAI_API_KEY`, por variables de entorno o desde la interfaz.

## Instalación

### Opción 1 — script de instalación (recomendado)

```bash
git clone https://github.com/RuoJi6/ARTEX.git
cd ARTEX
./install.sh
```

El script admite despliegue con Docker y compilación local:

- **Docker (recomendado)**: usa `docker-compose.yml` (postgres, docker-socket-proxy,
  artex, la pasarela transparente artex-gateway y contenedores artex-sandbox sin
  privilegios creados al vuelo). Rellena solo `ARTEX_HOST_DATA_DIR`,
  `ARTEX_GATEWAY_TOKEN` y una `POSTGRES_PASSWORD` aleatoria.
- **Compilación local**: elige base de datos (PostgreSQL existente o uno levantado con
  Docker), genera `config.json`, compila un binario único con el frontend embebido y
  arranca.

También acepta instalación no interactiva:

```bash
./install.sh --docker --yes
```

Al terminar, abre **http://localhost:8787**: la primera visita redirige a `/setup` para
fijar la contraseña de administración.

### Opción 2 — Docker Compose manual

```bash
git clone https://github.com/RuoJi6/ARTEX.git
cd ARTEX
cp .env.example .env          # fija POSTGRES_PASSWORD, ARTEX_HOST_DATA_DIR, ARTEX_GATEWAY_TOKEN
docker compose up -d          # postgres + docker-socket-proxy + artex + artex-gateway
```

Todas las imágenes están publicadas para `linux/amd64` y `linux/arm64`:
`ruoji6/artex:<tag>`, `ruoji6/artex-gateway:<tag>` y `ruoji6/artex-sandbox:<tag>`
(por defecto `latest`).

#### Límites de memoria y procesos

- **Contenedor**: `artex` arranca con **4 GiB de memoria y 512 procesos/hilos** y sin
  swap; PostgreSQL no queda sujeto a esos límites. Se cambian con
  `ARTEX_MEMORY_LIMIT` y `ARTEX_PIDS_LIMIT` en `.env`. Tras editar Compose o `.env`,
  recrea el contenedor con `docker compose up -d artex`: una actualización del binario
  en caliente no cambia los límites del contenedor.
- **Por comando**: los comandos de shell y los scripts Python tienen **2048 MiB** y
  **120 s** por defecto. Un `timeout_ms` explícito se limita a 600 s. Se ajustan con
  `ARTEX_TOOL_MEMORY_LIMIT_MB` y `ARTEX_TOOL_TIMEOUT_S`; poner el límite de memoria a
  `0` desactiva la protección por comando.
- **Aplicación**: con cgroup v2 delegado el núcleo hace cumplir el límite de memoria y,
  si el controlador de PID está activo, `ARTEX_TOOL_PIDS_LIMIT` (256 por defecto, `0`
  lo desactiva). En contenedores sin privilegios con cgroups de solo lectura se recurre
  a muestreo de RSS del árbol de procesos: no es un techo duro.
- Para ver los límites efectivos: los logs de arranque y `GET /api/system/metrics`
  (campo `limits`).

Los servidores MCP remotos aceptan `http` (Streamable HTTP) y `sse` (SSE heredado) en
los ajustes del sistema. Para SSE heredado, introduce la URL `/sse` y las cabeceras,
por ejemplo `Authorization=Bearer <token>`.

### Opción 3 — binarios ya compilados

Descarga el archivo de tu plataforma desde [Releases](https://github.com/RuoJi6/ARTEX/releases).
Dentro encontrarás `artex`, `start.sh` (`start.bat` en Windows), `skills/` y
`config.example.json`:

```bash
cp config.example.json config.json   # configura la conexión a la base de datos
./start.sh                           # http://localhost:8787
```

> Arranca con `start.sh` / `start.bat`, no ejecutando `./artex` directamente: el
> supervisor mira el código de salida para reiniciar y es **imprescindible** para la
> actualización desde la interfaz. Como demonio: `nohup ./start.sh >artex.log 2>&1 &`.

### Opción 4 — compilar el binario desde el código

```bash
cd web && npm ci && npm run build:static && cd ..
mkdir -p server/webui/dist
cp -r web/out/. server/webui/dist
CGO_ENABLED=0 go build -tags embedui -o artex ./cmd/artex
./start.sh
```

`-tags embedui` mete el frontend dentro del binario.

### Opción 5 — archivos de release multiplataforma

```bash
./build.sh --release
# salida: dist/artex-0.3.3-*.zip
```

Por defecto compila Linux amd64/arm64, macOS amd64/arm64 y Windows amd64. Los binarios
con UPX pueden fallar en algunos núcleos o políticas de seguridad, así que UPX está
desactivado salvo que pases `--upx`. Los objetivos se ajustan con `ARTEX_TARGETS`.

## Actualización

- **Desde la interfaz (recomendado)**: el panel descarga la nueva versión, la prepara y
  el supervisor la aplica al reiniciar. Requiere arrancar con `start.sh`.
- **Docker**: en el directorio de despliegue (con `update.sh` y `docker-compose.yml`):

```bash
./update.sh --upgrade --tag vX.Y.Z
```

## Copia de seguridad y migración

El panel incluye copia de seguridad y restauración de un clic desde los ajustes del
sistema, pensada para mover una instalación completa entre máquinas. Los detalles y
las advertencias están en [README_EN.md](README_EN.md).

## Licencia

AGPL-3.0. Consulta [LICENSE](LICENSE).
