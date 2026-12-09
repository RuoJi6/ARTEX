# ARTEX

Sistema autônomo de testes de invasão com IA (backend em Go + frontend Next.js).

[中文](README.md) | [English](README_EN.md) | [Español](README_ES.md) | **Português**

> Esta é uma tradução de referência. A documentação completa —cada opção de
> implantação, todas as variáveis de ambiente e o detalhe do sandbox— está em
> [README_EN.md](README_EN.md). Em caso de divergência, vale o inglês.

## O que é o ARTEX

O ARTEX executa testes de invasão de forma autônoma. Um planejador decompõe o
objetivo em intenções, vários workers as executam com ferramentas reais através de um
proxy de gravação, e tudo o que é observado —fatos, ativos, achados— fica num grafo de
exploração que o próprio sistema consulta para decidir o próximo passo. No fim redige
um relatório por achado e um resumo da tarefa.

Inclui captura de tráfego com MITM, grafo de ativos com cobertura, relatórios em
Markdown e modo sandbox em contêiner para isolar a execução das ferramentas.

## Capturas

> Experimente a interface completa na [demo ao vivo](https://artex-demo-ruoji6.vercel.app/).

| Painel (resumo / consumo de tokens / atividade) | Lista de tarefas |
| :---: | :---: |
| ![Painel](screenshots/dashboard.png) | ![Tarefas](screenshots/tasks.png) |

| Execução da tarefa (sessões / chamadas de ferramenta) | Grafo de exploração |
| :---: | :---: |
| ![Execução](screenshots/sessions.png) | ![Grafo](screenshots/graph.png) |

| Achados | Ativos |
| :---: | :---: |
| ![Achados](screenshots/findings.png) | ![Ativos](screenshots/assets.png) |

| Grafo de cobertura de ativos |
| :---: |
| ![Cobertura](screenshots/assets_test.png) |

## Requisitos

- **PostgreSQL** é obrigatório.
- A exploração autônoma precisa de um **LLM**: `ANTHROPIC_API_KEY` ou
  `OPENAI_API_KEY`, por variáveis de ambiente ou pela interface.

## Instalação

### Opção 1 — script de instalação (recomendado)

```bash
git clone https://github.com/RuoJi6/ARTEX.git
cd ARTEX
./install.sh
```

O script aceita implantação com Docker e compilação local:

- **Docker (recomendado)**: usa `docker-compose.yml` (postgres, docker-socket-proxy,
  artex, o gateway transparente artex-gateway e contêineres artex-sandbox sem
  privilégios criados na hora). Preenche apenas `ARTEX_HOST_DATA_DIR`,
  `ARTEX_GATEWAY_TOKEN` e uma `POSTGRES_PASSWORD` aleatória.
- **Compilação local**: escolhe banco de dados (PostgreSQL existente ou um levantado com
  Docker), gera `config.json`, compila um binário único com o frontend embutido e sobe.

Também aceita instalação não interativa:

```bash
./install.sh --docker --yes
```

Ao terminar, abra **http://localhost:8787**: a primeira visita redireciona para
`/setup` para definir a senha de administração.

### Opção 2 — Docker Compose manual

```bash
git clone https://github.com/RuoJi6/ARTEX.git
cd ARTEX
cp .env.example .env          # defina POSTGRES_PASSWORD, ARTEX_HOST_DATA_DIR, ARTEX_GATEWAY_TOKEN
docker compose up -d          # postgres + docker-socket-proxy + artex + artex-gateway
```

Todas as imagens são publicadas para `linux/amd64` e `linux/arm64`:
`ruoji6/artex:<tag>`, `ruoji6/artex-gateway:<tag>` e `ruoji6/artex-sandbox:<tag>`
(padrão `latest`).

#### Limites de memória e processos

- **Contêiner**: `artex` sobe com **4 GiB de memória e 512 processos/threads** e sem
  swap; o PostgreSQL não fica sujeito a esses limites. Mudam-se com
  `ARTEX_MEMORY_LIMIT` e `ARTEX_PIDS_LIMIT` no `.env`. Depois de editar o Compose ou o
  `.env`, recrie o contêiner com `docker compose up -d artex`: atualizar o binário em
  execução não altera os limites do contêiner.
- **Por comando**: comandos de shell e scripts Python têm **2048 MiB** e **120 s** por
  padrão. Um `timeout_ms` explícito é limitado a 600 s. Ajustam-se com
  `ARTEX_TOOL_MEMORY_LIMIT_MB` e `ARTEX_TOOL_TIMEOUT_S`; colocar o limite de memória em
  `0` desativa a proteção por comando.
- **Aplicação**: com cgroup v2 delegado o kernel faz cumprir o limite de memória e, se o
  controlador de PID estiver ativo, `ARTEX_TOOL_PIDS_LIMIT` (256 por padrão, `0`
  desativa). Em contêineres sem privilégios com cgroups somente leitura usa-se
  amostragem de RSS da árvore de processos: não é um teto rígido.
- Para ver os limites efetivos: os logs de inicialização e `GET /api/system/metrics`
  (campo `limits`).

Servidores MCP remotos aceitam `http` (Streamable HTTP) e `sse` (SSE legado) nas
configurações do sistema. Para SSE legado, informe a URL `/sse` e os cabeçalhos, por
exemplo `Authorization=Bearer <token>`.

### Opção 3 — binários já compilados

Baixe o arquivo da sua plataforma em [Releases](https://github.com/RuoJi6/ARTEX/releases).
Dentro estão `artex`, `start.sh` (`start.bat` no Windows), `skills/` e
`config.example.json`:

```bash
cp config.example.json config.json   # configure a conexão com o banco
./start.sh                           # http://localhost:8787
```

> Inicie com `start.sh` / `start.bat`, não executando `./artex` diretamente: o
> supervisor lê o código de saída para reiniciar e é **obrigatório** para a atualização
> pela interface. Como daemon: `nohup ./start.sh >artex.log 2>&1 &`.

### Opção 4 — compilar o binário a partir do código

```bash
cd web && npm ci && npm run build:static && cd ..
mkdir -p server/webui/dist
cp -r web/out/. server/webui/dist
CGO_ENABLED=0 go build -tags embedui -o artex ./cmd/artex
./start.sh
```

`-tags embedui` embute o frontend no binário.

### Opção 5 — arquivos de release multiplataforma

```bash
./build.sh --release
# saída: dist/artex-0.3.3-*.zip
```

Por padrão compila Linux amd64/arm64, macOS amd64/arm64 e Windows amd64. Binários com
UPX podem falhar em alguns kernels ou políticas de segurança, por isso o UPX fica
desativado a menos que você passe `--upx`. Os alvos são ajustados com `ARTEX_TARGETS`.

## Atualização

- **Pela interface (recomendado)**: o painel baixa a nova versão, prepara e o supervisor
  aplica ao reiniciar. Exige iniciar com `start.sh`.
- **Docker**: no diretório de implantação (com `update.sh` e `docker-compose.yml`):

```bash
./update.sh --upgrade --tag vX.Y.Z
```

## Backup e migração

O painel inclui backup e restauração em um clique nas configurações do sistema,
pensados para mover uma instalação completa entre máquinas. Detalhes e avisos estão em
[README_EN.md](README_EN.md).

## Licença

AGPL-3.0. Veja [LICENSE](LICENSE).
