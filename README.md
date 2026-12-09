# 🪙 BitDash-standalone
 
<p align="center">
  <img src="https://img.shields.io/badge/Go-1.22+-00ADD8?logo=go&logoColor=white" alt="Go 1.22+">
  <img src="https://img.shields.io/badge/Python-3.11+-3776AB?logo=python&logoColor=white" alt="Python 3.11+">
  <img src="https://img.shields.io/badge/SQLite-Local%20DB-003B57?logo=sqlite&logoColor=white" alt="SQLite Local DB">
  <img src="https://img.shields.io/badge/Local--First-100%25%20Offline-2EA44F" alt="Local-First 100% Offline">
  <img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="License MIT">
</p>
<p align="center">
  <strong>Aplicação local-first para gestão de lançamentos e retiradas de criptoativos, com dashboards analíticos 100% standalone — sem backend externo, sem nuvem.</strong>
</p>
---
 
## 📑 Navegue pelo projeto
 
| 🎯 [Visão geral](#-visão-geral) | 🚀 [Início rápido](#-início-rápido) | 🏗️ [Estrutura](#-estrutura-do-workspace) | 📋 [Arquitetura](#-arquitetura) | ✅ [Funcionalidades](#-funcionalidades) | 📜 [Changelog](#-changelog) |
|:---:|:---:|:---:|:---:|:---:|:---:|
 
---
 
## 🎯 Visão geral
 
**BitDash-standalone** é uma aplicação local para controle e análise de movimentações de criptoativos. Seu objetivo é registrar lançamentos e retiradas, consolidar informações por ativo e visualizar indicadores e gráficos sem depender de backend externo ou armazenamento em nuvem. Todos os dados são mantidos localmente, em banco SQLite e/ou em uma estrutura de pasta reconhecida pelo aplicativo.
 
> *"Seus dados de cripto não precisam morar na nuvem de outra pessoa."*
 
### ✨ Por que local-first?
 
- **Privacidade**: nenhum dado de carteira ou transação sai da sua máquina.
- **Simplicidade operacional**: sem servidores para manter, sem contas para criar.
- **Portabilidade**: a pasta `BitDashData/` pode ser copiada, movida ou versionada como um único pacote.
- **Resiliência**: backup e restauração simples via export/import de JSON/CSV, sem dependência de terceiros.
---
 
## 🚀 Início rápido

### Como rodar

Pré-requisitos: **Go 1.22+**. Python 3.11+ é opcional (motor analítico, ainda em construção).

```bash
cd bitdash-standalone
make dev            # ou: go run ./cmd/bitdash
make package        # gera bin/bitdash (no Windows: go build -o bin/bitdash.exe ./cmd/bitdash)
```

O app sobe em `http://127.0.0.1:8080` (só na sua máquina) e abre o navegador. Templates, CSS e HTMX vão embutidos no executável: ele roda de qualquer pasta e sem internet.

### Primeira execução: senha do cofre e moeda base

1. O app cria a pasta `BitDashData/` (padrão: `%USERPROFILE%\BitDashData` no Windows, `~/BitDashData` no Linux/macOS; troque com `BITDASH_WORKSPACE_PATH`).
2. A tela **Proteja seus dados** pede a **moeda base** (BRL, USD ou EUR) e uma **senha** (mínimo 8 caracteres).
3. Os dados passam a viver em `bitdash.vault.zip`, cifrado com **AES-256** (padrão WinZip AE-2, abre no 7-Zip com a mesma senha).

> ⚠️ Não existe recuperação de senha. Esqueceu a senha, perdeu o acesso aos dados.

### Cofre de dados

| Momento | O que acontece |
| --- | --- |
| Abrir o app | Servidor sobe **sem** dados; tudo redireciona para `/unlock` |
| Digitar a senha | O banco é decifrado para `temp/` e aberto; migrations aplicadas |
| Usando | Alterações regravadas no cofre a cada minuto (`BITDASH_AUTOSAVE_MINUTES`) |
| Botão **Bloquear**, 15 min parado ou fechar o app (Ctrl+C / fechar a janela) | Cofre regravado e o banco em claro apagado |
| Queda (luz, kill) | Na próxima abertura, após a senha, as últimas alterações são recuperadas |

5 senhas erradas seguidas exigem 30 s de espera. A senha nunca vai para disco nem para o log.

---
 
## 🏗️ Estrutura do workspace
 
```text
📦 BitDashData/
├─ 📄 bitdash.vault.zip          # cofre: banco SQLite cifrado (AES-256)
├─ 📄 bitdash.vault.zip.bak      # versão anterior do cofre
├─ 📄 bitdash.config.json        # configurações do app
├─ 📁 backups/
│  ├─ backup-YYYY-MM-DD.json
│  └─ backup-YYYY-MM-DD.db
├─ 📁 exports/
│  ├─ transactions-YYYY-MM-DD.csv
│  └─ dashboard-YYYY-MM-DD.json
├─ 📁 logs/
│  └─ bitdash.log
└─ 📁 temp/                      # banco em claro só enquanto desbloqueado
```
 
> Armazenado por padrão em `%USERPROFILE%\BitDashData` (Windows) ou `~/BitDashData` (Unix-like), com possibilidade de backup/export/import em JSON/CSV.
 
---
 
## 📋 Arquitetura
 
BitDash adota uma arquitetura **dual runtime**: Go como host da aplicação e Python como motor analítico, com SQLite como armazenamento local oficial.
 
```mermaid
flowchart TD
    U[Usuário] -->|Acessa via browser| L1
 
    subgraph L1["Camada 1 — BitDash Web Host (Go)"]
        direction TB
        G1[Servidor local :8080]
        G2[CRUD de ativos e transações]
        G3[Gestão do workspace]
        G4[Dispara relatórios]
    end
 
    subgraph L2["Camada 2 — BitDash Analytics Engine (Python)"]
        direction TB
        P1[Cálculo de preço médio]
        P2[Agregações mensais]
        P3[Consolidação por ativo]
        P4[Relatórios CSV/Excel/PDF]
    end
 
    subgraph L3["Camada 3 — Storage"]
        direction TB
        S1[(SQLite)]
        S2[BitDashData/]
    end
 
    L1 -->|Chama para cálculos pesados| L2
    L1 -->|Lê/escreve| L3
    L2 -->|Lê/escreve| L3
```
 
### 📌 Papéis e responsabilidades
 
| Componente | Responsabilidades | Exemplos de endpoints/funções |
| --- | --- | --- |
| **Go** (host) | Sobe servidor local, renderiza UI, CRUD, gerencia workspace, chama o motor Python | `GET /dashboard`, `POST /transactions`, `POST /workspace/select` |
| **Python** (analytics) | Cálculo de métricas, consolidação de séries temporais, geração de relatórios | `calculate_dashboard_summary()`, `calculate_average_price_by_asset()` |
| **SQLite** (storage) | Fonte oficial de persistência local | `bitdash.db` |
 
### 🏷️ Stack-alvo
 
| Camada | Tecnologia | Papel |
| --- | --- | --- |
| Aplicação principal | **Go** | Servidor local, CRUD, UI via browser, gestão do workspace |
| Motor analítico | **Python** | Analytics, consolidação, cálculo de indicadores, relatórios/exportações |
| Persistência | **SQLite** | Armazenamento local oficial |
| Interface | **Browser local** | Interface do usuário |
| Workspace | **BitDashData/** | Diretório padrão do app |
 
---
 
## ✅ Funcionalidades
 
### Versão 1 — MVP
 
- [x] Rodar o app localmente
- [x] Salvar tudo na própria máquina
- [x] Pasta estruturada padrão do BitDash
- [x] Dados protegidos por senha (cofre .zip AES-256)
- [ ] Cadastrar ativos, lançamentos e retiradas
- [ ] Visualizar um dashboard com indicadores e gráficos
- [ ] Fazer backup/restauração dos dados de forma simples
---
 
## 📜 Changelog
 
Mudanças documentadas seguem o formato [Keep a Changelog](https://keepachangelog.com/pt-BR/1.0.0/).
 
```text
## [Unreleased]
### Added
- Cofre de dados: banco SQLite dentro de .zip AES-256 com senha, tela de criação/desbloqueio, bloqueio manual, por inatividade e ao fechar, recuperação após queda.
- Escolha da moeda base (BRL/USD/EUR) na primeira abertura.
- Templates, CSS e HTMX embutidos no executável (roda offline e de qualquer pasta).
- Estrutura padrão de workspace (BitDashData/) e migrations automáticas.
### Fixed
- Layout base renderizava sem `<head>` (HTMX nunca carregava).
### Planned
- Cadastro de ativos e transações, dashboard com gráficos, backup/restauração, motor Python.
```
 
 
---
 
## 🛠️ Ferramentas / Stack
 
| Ferramenta | Uso | Link |
| --- | --- | --- |
| Go | Aplicação principal, servidor local, CRUD | https://go.dev |
| Python | Motor analítico, relatórios e indicadores | https://python.org |
| SQLite | Persistência local oficial | https://sqlite.org |
 
---
 
## 📄 Licença
 
Este projeto está licenciado sob a [Licença MIT](LICENSE).
 
---
 
<p align="center">
  Feito com ❤️ para quem quer controlar seus criptoativos sem depender da nuvem.
</p>
<p align="center">
  <a href="#-bitdash-standalone">⬆️ Voltar ao topo</a>
</p>