# Feelio architecture

High-level view for reviewers. Detail lives in `README.md`, `REALTIME.md` and `MEMORY.md`.

## System diagram

```mermaid
---
config:
  layout: elk
  elk:
    mergeEdges: false
    nodePlacementStrategy: BRANDES_KOEPF
---
flowchart TB
  %% ---------- Clients ----------
  subgraph CLIENT["Client: mobile-first web app (desktop and phone browsers)"]
    direction TB
    UI["Next.js UI<br/>family, call, history, insights"]
    CALL["Call client<br/>mic capture, transcript collector"]
    AVATAR["3D avatar in the browser<br/>Three.js + TalkingHead<br/>HeadAudio viseme lip-sync<br/>(no avatar server)"]
    UI --- CALL
    CALL -- "audio out" --> AVATAR
  end

  %% ---------- Backend ----------
  subgraph SERVER["Feelio server: single Go binary on Google Cloud Run"]
    direction TB
    API["REST API (chi)<br/>sign up, sign in, profile,<br/>family members, calls, insights"]
    AUTH["Auth<br/>argon2id + JWT<br/>30 s WebSocket tickets"]
    LIVE["Call manager<br/>prompt builder (persona, safety,<br/>profile, memory briefing)<br/>checkpoints, sweeper"]
    BRIDGE["Gemini Live bridge<br/>WebSocket relay"]
    MINT["Ephemeral token minter<br/>OpenAI / Azure"]
    SUM["Summary worker<br/>summary, next steps,<br/>risk-keyword flags"]
    STATIC["Static frontend host"]
    API --- AUTH
    API --> LIVE
    LIVE --> BRIDGE
    LIVE --> MINT
    LIVE --> SUM
  end

  %% ---------- Memory ----------
  subgraph MEMORY["Chronograph memory (knowledge graph over time)"]
    direction TB
    JOBS["Durable job queue + worker"]
    L1["LLM layer 1<br/>extract claims from transcript"]
    L2["LLM layer 2<br/>entities (nodes) and relationships (edges)"]
    RES["Entity resolver<br/>embeddings + pgvector match"]
    INS["Insights + memory card<br/>feelings, people, topics,<br/>what helps, recent changes"]
    JOBS --> L1 --> L2 --> RES
  end

  %% ---------- Data ----------
  subgraph DATA["PostgreSQL (Neon) + pgvector"]
    direction LR
    REL[("Relational data<br/>users, profiles, calls,<br/>transcripts, summaries")]
    KG[("Knowledge graph<br/>nodes, edges, append-only<br/>mention log, embeddings")]
  end

  %% ---------- External AI ----------
  subgraph AI["Model providers"]
    direction TB
    GLIVE["Gemini Live<br/>(default voice engine)"]
    OAI["OpenAI Realtime /<br/>Azure OpenAI Realtime"]
    GTXT["Gemini text models<br/>summaries (with fallback model)"]
    EMB["Embedding model"]
  end

  %% ---------- Flows ----------
  UI -- "HTTPS REST" --> API
  CLIENT -. "static site" .- STATIC

  CALL <-- "Path A: WebSocket audio<br/>LIVE_PROVIDER=gemini" --> BRIDGE
  BRIDGE <-- "Live API stream" --> GLIVE

  CALL -- "Path B step 1: request session" --> MINT
  MINT -- "short-lived token" --> OAI
  CALL <-- "Path B step 2: WebRTC audio<br/>direct, token only" --> OAI

  API --> REL
  LIVE --> REL
  SUM --> GTXT
  SUM --> REL

  SUM -- "finished call queued" --> JOBS
  L1 -.-> AI
  L2 -.-> AI
  RES --> EMB
  RES --> KG
  L2 --> KG
  KG --> INS
  INS -- "briefing at next call" --> LIVE
  INS -- "insights API" --> API
  REL --> JOBS
```

## Call flow (sequence)

```mermaid
sequenceDiagram
  autonumber
  participant B as Browser (Three.js avatar)
  participant S as Feelio server (Go)
  participant V as Voice engine
  participant DB as PostgreSQL + pgvector
  participant M as Memory worker
  participant G as Gemini (summary)

  B->>S: Start call (JWT)
  S->>DB: Load profile + memory briefing
  S-->>B: Session (WebSocket ticket or ephemeral token)
  alt Gemini Live
    B->>S: Audio over WebSocket
    S->>V: Relay to Gemini Live
    V-->>S: Audio + transcript
    S-->>B: Audio + transcript
  else OpenAI / Azure Realtime
    B->>V: WebRTC audio (direct, short-lived token)
    V-->>B: Audio + transcript
    B->>S: Transcript checkpoints
  end
  B->>B: Audio drives visemes, avatar lip-syncs
  B->>S: End call
  S->>DB: Save transcript (no audio stored)
  S->>G: Summarise (fallback model on failure)
  G-->>S: Summary + next steps
  S->>DB: Save summary, risk flags
  S->>M: Queue knowledge-graph job
  M->>M: Layer 1 claims, layer 2 nodes and edges
  M->>DB: Update graph, mentions, embeddings
```

## Key design points

- **One binary, one image.** The Go server serves REST, the call WebSocket and the static frontend on Cloud Run.
- **Two voice paths, one switch.** `LIVE_PROVIDER` selects Gemini Live (server relay over WebSocket) or OpenAI / Azure Realtime (browser connects directly over WebRTC with a short-lived token). Summaries, history and memory work the same for both.
- **Avatar runs in the browser.** Three.js renders the TalkingHead avatar. HeadAudio turns the audio into visemes for lip-sync, so there is no avatar server and no per-minute avatar cost.
- **Audio is never stored.** Only text transcripts and summaries are saved.
- **Keys stay on the server.** The browser never holds provider keys or the system prompt.
- **Memory evolves.** Each finished call updates a per-child knowledge graph (Chronograph design). The graph feeds parent Insights and a short briefing for the next call.
