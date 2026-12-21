<p align="center">
  <img src="docs/minilogo884x484.png" width="300" alt="mlc-localembed logo">
</p>

# mlc-localembed v0.3.7

> **[mlcgo.eu](https://mlcgo.eu)** — Werkzeuge, Bibliotheken und Handbücher


[![Go Version](https://img.shields.io/github/go-mod/go-version/hmsoft0815/mlc-localembed)](https://golang.org)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)
[![Air Gapped](https://img.shields.io/badge/Sicherheit-Air--Gapped-blue.svg)](#motivation)

LocalEmbed ist ein leistungsstarker Go-basierter Dienst zur Erzeugung von Texteinbettungen (Embeddings) unter Verwendung der ONNX-Runtime. Es bietet eine Ollama-kompatible API zur einfachen Integration in bestehende AI-Workflows.

## Plattform-Unterstützung

LocalEmbed läuft nahezu überall:
- **macOS**: Native Unterstützung für Apple Silicon (M1, M2, M3, M4, M5) und Intel Macs.
- **Windows**: Volle Unterstützung via NSIS-Installer und `start.bat`-Launcher im Vordergrund.
- **Linux**: Getestet auf Ubuntu Server (x64), aber kompatibel mit den meisten modernen Distributionen.

## Hardware & Performance

### CPU-First Strategie
Standardmäßig nutzt LocalEmbed **ausschließlich die CPU**. Für die meisten Embedding-Modelle (wie BGE oder E5) sind moderne CPUs mehr als schnell genug, um Latenzen im Sub-Millisekundenbereich zu liefern. Dies erlaubt den Betrieb auf fast jeder Hardware – von modernen MacBooks bis hin zu ausgedienten Servern oder günstigen Mini-PCs – ohne teure GPUs oder komplexe Treiberinstallationen.

### Optionale GPU-Beschleunigung
Obwohl die CPU der Standard ist, kann die GPU-Beschleunigung (CUDA, CoreML, DirectML) über die `config.yaml` oder Kommandozeilenparameter aktiviert werden, sofern Ihre Hardware dies unterstützt.

### Benchmark: CPU vs GPU (Apple M2 Ultra)

Zur Validierung der CPU-First-Strategie haben wir die Embedding-Latenz auf einem Apple M2 Ultra (macOS, arm64, ONNX Runtime 1.17.0) gemessen — den CPU-Execution-Provider im Vergleich zum CoreML-GPU-Provider.

**Methodik:** `POST /api/embed`, 3 Warmup- + 10 gemessene sequenzielle Anfragen pro Modell, eindeutiger Text pro Anfrage (damit der LRU-Cache das Ergebnis nicht verfälscht). Werte sind End-to-End-Latenz inkl. HTTP, gemessen am 19.12.2026.

| Modell | CPU (4 Threads) | CPU (12 Threads) | GPU (CoreML) |
|--------|----------------:|-----------------:|-------------:|
| multilingual-e5-small | 79,9 ms | 37,2 ms | 252,4 ms |
| nomic-embed-text | 342,2 ms | 136,9 ms | 546,9 ms |
| all-minilm | 42,3 ms | 18,4 ms | 120,8 ms |
| Xenova/bge-small-en-v1.5 | 84,0 ms | 35,8 ms | 232,4 ms |
| **Durchschnitt** | **137,1 ms** | **57,1 ms** | **288,1 ms** |

**Ergebnis:** Für kleine Embedding-Modelle gewinnt die CPU deutlich — mit den Standard-4-Threads rund 2× schneller als CoreML, mit 12 Threads rund 5× schneller. Bei dieser Modellgröße kosten die Graph-Partitionierung und der CPU↔GPU-Datentransfer bei CoreML mehr, als die GPU beim Rechnen spart. Die GPU-Beschleunigung ist deshalb standardmäßig deaktiviert; auf Apple Silicon empfehlen wir stattdessen `intra_op_num_threads: 12` (Default in der `config.yaml`). Auf Xeon-Systemen mit vielen Kernen die Thread-Grenze niedrig halten (siehe Technische Hinweise unten).

## Server-Verwaltung

- **macOS**: Native Swift-Statusbar-App samt `launchd`-Hintergrunddienst.
- **Windows**: Server im Vordergrund über `start.bat` starten; für Autostart den Windows-Taskscheduler oder einen Service-Wrapper wie nssm verwenden.

## Motivation

Das Hauptziel von LocalEmbed ist es, eine **kosteneffiziente und effiziente Infrastruktur** für AI-Anwendungen bereitzustellen. Während leistungsstarke Dienste wie Ollama oder kommerzielle APIs hervorragend für den Betrieb großer Sprachmodelle (LLMs) wie Gemma, Llama oder GPT-4 geeignet sind, kann deren Nutzung für umfangreiche Embedding-Aufgaben teuer sein oder unnötige Latenzen verursachen.

Wir nutzen dieses Tool intern für **RAG (Retrieval-Augmented Generation)** Workflows sowie unser internes Hilfesystem. Bei RAG müssen Dokumente häufig eingebettet und indiziert werden, um dem LLM Kontext bereitzustellen. Durch die lokale Verarbeitung dieser Embeddings erreichen Sie:
- **Golang** :
Go ermöglicht es uns, ein einzelnes, hochperformantes Binary mit minimalen externen Abhängigkeiten zu verteilen.

- **Kosteneinsparungen**: Keine Kosten pro Token für das Einbetten großer Datensätze zur Indizierung.

- **Effizienz**: Die optimierte ONNX-Ausführung ist für kleine Embedding-Modelle oft schneller als allgemeine LLM-Runner.

- **Trennung der Zuständigkeiten**: Halten Sie Ihre "schwere" LLM-Verarbeitung getrennt von Ihren "hochfrequenten" Embedding-Aufgaben.

- **CPU-First Strategie**: Wir setzen bewusst auf die CPU-Ausführung. Während GPU-Unterstützung jederzeit möglich ist, erlaubt die CPU-Optimierung den Betrieb auf nahezu jeder Hardware – von modernen M1/M2-Chips bis hin zu ausgedienten Servern oder günstigen Mini-PCs, ohne dass teure GPUs oder komplexe Treiber-Setups nötig sind.

Dies sollte auf moderner Hardware (z.B. M1 etc.) kein Problem sein – aber seien Sie gewarnt, ältere CPUs könnten bei einigen Modellen Probleme verursachen (siehe unten).

## Features

- **Schnell & Leichtgewichtig**: Entwickelt in Go mit ONNX Runtime für minimalen Overhead.
- **Ollama & OpenAI kompatibel**: Unterstützt `/api/embed` (Ollama) und `/api/embeddings` (OpenAI/Legacy Ollama) Endpunkte.
- **Konfigurierbar**: Modelle und Runtime-Einstellungen lassen sich einfach über YAML verwalten.
- **Ressourcen-Management**: Integrierter Schutz für Multi-Core-Systeme (Xeon Freeze-Schutz) sowie **automatisches Entladen ungenutzter Modelle** (`model_idle_timeout`, z. B. `10m`) zur RAM-Freigabe — bei Bedarf werden Modelle transparent wieder nachgeladen.
- **Netzwerk-Isolation**: 100% Air-Gapped Laufzeit, sobald die Modelle vorgeladen sind.
- **Monitoring**: Integrierte Statistik- und Health-Endpunkte für den Produktionseinsatz.
- **Stabilität**: Schutz vor Speicherüberlastung durch konfigurierbare Nebenläufigkeitsbegrenzung (Concurrency Limit).

## Konfiguration

Die Einstellungen werden über die `config.yaml` oder Umgebungsvariablen (diese haben Vorrang) verwaltet.

### Umgebungsvariablen

| Variable | Beschreibung | Standardwert |
|----------|-------------|---------|
| `MLC_PORT` | Server-Port | `9142` |
| `MLC_LOG_LEVEL` | Log-Level (`info`, `debug`) | `info` |
| `MLC_MAX_CONCURRENCY` | Globales Limit für gleichzeitige Anfragen | `4` |
| `MLC_MODEL_IDLE_TIMEOUT` | Automatisches Entladen ungenutzter Modelle (z. B. `10m`, `0` zum Deaktivieren) | Aus Config |
| `MLC_CACHE_DIR` | Pfad zum Modell-Cache | `./mlcembed` |
| `MLC_INTRA_THREADS` | ONNX intra-op Threads | Aus Config |
| `MLC_INTER_THREADS` | ONNX inter-op Threads | Aus Config |
| `MLC_DEFAULT_MODEL` | Standard-Modellname | Aus Config |

### config.yaml

```yaml
server:
  port: 9142
  model_idle_timeout: "10m" # Ungenutzte Modelle automatisch entladen (0 zum Deaktivieren)

onnx:
  intra_op_num_threads: 12 # Threads limitieren, um System-Einfrieren zu verhindern (12 = auf Apple Silicon abgestimmt; auf Xeon niedrig halten)
  inter_op_num_threads: 4

models:
  default: "nomic-ai/nomic-embed-text-v1.5"
  available:
    - name: "multilingual-e5-small"
      enabled: true
    - name: "nomic-ai/nomic-embed-text-v1.5"
      enabled: true
    - name: "Xenova/bge-small-en-v1.5"
      enabled: true
    - name: "all-minilm"
      enabled: true
    - name: "jinaai/jina-embeddings-v2-base-code"
      enabled: true
    - name: "Qwen/Qwen3-Embedding-0.6B"
      aliases: ["qwen3-embedding", "qwen3-embedding:0.6b", "qwen3-embedding-0.6b"]
      pooling: "last_token"
      dim: 1024
      enabled: true
    - name: "google/embeddinggemma-300m"
      aliases: ["embeddinggemma", "embeddinggemma:300m", "embeddinggemma-300m"]
      dim: 768
      enabled: true
    - name: "BAAI/bge-small-en-v1.5"
      enabled: false # Standardmäßig deaktiviert wegen fehlender Intel VNNI Unterstützung
```

> **Hinweis**: Ich teste derzeit nur mit den oben aufgeführten Modellen. Falls Sie weitere Modelle finden, die mit dieser Infrastruktur gut funktionieren, freue ich mich über einen Hinweis! Gerne nehme ich diese dann in die Standard-Konfiguration mit auf.

### Technische Hinweise

- **ONNX Runtime 1.22.0**: Moderne Opset-21 / IR-v10-Modelle (wie `google/embeddinggemma-300m`) benötigen ONNX Runtime ≥ 1.18. Bei einem Upgrade von älteren Versionen einmal `task download-onnx` ausführen.
- **Xeon Freeze-Schutz**: Auf einigen Systemen mit vielen Kernen (z. B. Xeon-Prozessoren) versucht die ONNX-Runtime unter Umständen, alle verfügbaren Kerne zu nutzen, was zu Systeminstabilität führen kann. Wir limitieren `intra_op_num_threads` standardmäßig, um einen stabilen Betrieb zu gewährleisten.
- **Intel VNNI Unterstützung**: Einige optimierte Modelle benötigen den Intel VNNI Befehlssatz. Wenn Ihre CPU dies nicht unterstützt (z. B. ältere Prozessoren oder Nicht-Intel CPUs), können bestimmte Modelle fehlschlagen oder langsam sein. Diese Modelle sind standardmäßig deaktiviert. Wenn ich es getestet habe, habe ich sogar meinen Xeon-Server zum Absturz gebracht (der keine Unterstützung dafür hatte).

## Benutzung

Das Projekt umfasst drei Hauptwerkzeuge im Verzeichnis `bin/`:

### 1. Preloader (`bin/preloader`)
Lädt Modelle von Hugging Face basierend auf Ihrer `config.yaml` herunter und bereitet sie vor.
```bash
# Optional: Hugging Face Token für geschützte Modelle angeben
export HF_TOKEN=ihr_token_hier
./bin/preloader
```

### 2. Server (`bin/mlcembedder`)
Startet den Ollama-kompatiblen API-Server.
```bash
./bin/mlcembedder
```
Der Server ist standardmäßig unter `http://localhost:9142` erreichbar.

> **Ollama Drop-in Replacement**: Um dies als Ersatz für den Ollama-Embedding-Dienst in bestehenden Tools zu nutzen, können Sie entweder die Konfiguration Ihres Tools auf Port `9142` ändern oder `MLC_PORT=11434` (Ollamas Standard-Port) setzen, bevor Sie den Server starten.

### 3. CLI-Tool (`bin/cli`)
Ein einfaches Werkzeug, um Embeddings direkt über die Kommandozeile zu testen.
```bash
./bin/cli -text "Ihr Text hier" -model "multilingual-e5-small"
```

## API Endpunkte

- `POST /api/embed`: Erzeugt Embeddings für einen oder mehrere Strings (Moderne Ollama-Kompatibilität).
- `POST /api/embeddings`: **OpenAI & Legacy Ollama kompatibler** Endpunkt. Er unterstützt das `prompt`-Feld und liefert ein standardisiertes OpenAI-Antwortformat, was ihn zu einem direkten Ersatz für viele bestehende KI-Tools macht.
- `GET /api/tags`: Listet verfügbare und aktivierte Modelle auf (Ollama-kompatibel).
- `GET /api/health`: Einfacher Gesundheitscheck (gibt Status und Version zurück).
- `GET /api/stats`: **(Neu in v0.3.0)** Gibt Nutzungsstatistiken zurück (Anzahl der Anfragen, Uptime, durchschnittliche Verarbeitungszeit pro Modell).
- `POST /api/test/similarity`: Direkter Vergleich einer Suchanfrage mit mehreren Dokumenten, um semantische Ähnlichkeitswerte zu erhalten.

### Similarity API Beispiel

```bash
curl -X POST http://localhost:9142/api/test/similarity \
  -H "Content-Type: application/json" \
  -d '{
    "model": "multilingual-e5-small",
    "query": "Was ist die Hauptstadt von Frankreich?",
    "documents": ["Paris ist die Hauptstadt.", "Berlin liegt in Deutschland.", "Die Sonne ist ein Stern."]
  }'
```

## Tests

Das Projekt umfasst sowohl Unit-Tests als auch Integrationstests.

### Unit-Tests (Go)
Führen Sie alle internen Tests aus:
```bash
go test -v ./...
```

### Integrationstests (Bash/Curl)
Erfordert einen laufenden Server.
```bash
./tests/run_curl_tests.sh
```

## Support & Consulting

Falls Sie professionelle Unterstützung, maßgeschneiderte Modell-Integrationen oder Hilfe bei Enterprise-Deployments benötigen, können Sie mich gerne kontaktieren. Ich biete Beratung für:

- **Performance-Optimierung**: Tuning für spezifische Server-Hardware (z. B. High-Core Xeon-Systeme).
- **Custom Models**: Integration und Optimierung spezieller ONNX-Embedding-Modelle.
- **Enterprise RAG**: Architektur-Design und Integration in bestehende RAG-Workflows.

Für Support-Anfragen öffnen Sie bitte ein **GitHub Issue** oder kontaktieren Sie mich über mein **GitHub-Profil**.

## Ähnliche Projekte & Credits

Obwohl LocalEmbed nun eine unabhängige Implementierung ist, wurde es von den Ideen anderer großartiger Projekte inspiriert. Wenn Sie nach Alternativen oder den ursprünglichen Bibliotheken suchen, schauen Sie sich diese an:

- [fastembed-go](https://github.com/anush008/fastembed-go) - Die ursprüngliche Go-Implementierung, die dieses Projekt inspiriert hat.
- [fastembed](https://github.com/qdrant/fastembed) - Die hocheffiziente Python-Bibliothek von Qdrant.
- [onnxruntime-go](https://github.com/yalue/onnxruntime_go) - Die essenziellen Go-Bindings für ONNX.
- [tokenizers](https://github.com/daulet/tokenizers) - Go-Bindings für Hugging Face Tokenizer.

## Danksagung

Dieses Projekt ist in erster Linie eine Infrastrukturschicht, die auf exzellenter Vorarbeit aufbaut. Ich bin dankbar, die folgenden Bibliotheken und Runtimes nutzen zu können:

- [onnxruntime-go](https://github.com/yalue/onnxruntime_go) für die performante Modellausführung.
- [tokenizers](https://github.com/daulet/tokenizers) für die Textverarbeitung.

LocalEmbed konzentriert sich darauf, den notwendigen "Klebstoff" bereitzustellen (Ollama-kompatible API, Thread-Management und Modell-Preloading), um diese Werkzeuge in einer Serverumgebung leicht zugänglich zu machen.

## Lizenz

MIT - Copyright (c) 2026 Michael Lechner

<!-- mlcai-private -->
## Projektdokumentation (`.mlcai/`)

`.mlcai/` ist ein **privates Git-Submodul**: interne Planung, Backlog und Arbeitsnotizen, gepflegt mit dem MLC Doc Hub. Es ist nicht öffentlich zugänglich — **ohne** `--recurse-submodules` klonen; für den Build wird es nicht gebraucht. Links nach `.mlcai/` funktionieren nur mit Zugriff (`git submodule update --init .mlcai`).
