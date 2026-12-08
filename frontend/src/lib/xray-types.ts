// Shapes shared by the X-ray route handlers and the client.

export interface Span {
  id: string;
  parent: string | null;
  service: string; // e.g. gateway-api, interaction-rpc
  op: string; // operation name, e.g. /interaction.InteractionService/LikeVideo
  start: number; // epoch ms
  duration: number; // ms
  kind: string; // server | client | producer | consumer | internal
  error: boolean;
  attrs: Record<string, string>;
}

export interface ServiceSample {
  name: string;
  up: boolean;
  cpuSeconds: number | null; // process_cpu_seconds_total
  shed: number; // requests dropped by load shedding (RPC ResourceExhausted, HTTP 503)
}

export interface BreakerSample {
  method: string;
  ok: number;
  failure: number;
  rejected: number;
}

export interface KafkaLag {
  group: string;
  topic: string;
  lag: number;
}

export interface MetricsSnapshot {
  at: number;
  services: ServiceSample[];
  requests: number; // HTTP requests the gateway answered
  rateLimited: number;
  breakers: BreakerSample[];
  fanout: { inboxesTotal: number; lastInboxes: number; lastMs: number };
  syncer: { lastRun: number; interval: number; flushedLikes: number } | null;
  kafka: KafkaLag[] | null; // null when Kafka is unreachable
}
