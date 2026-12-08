import { Kafka, logLevel, type Admin } from "kafkajs";
import type { KafkaLag } from "./xray-types";

// Consumer lag per group and topic, straight from the brokers.
const brokers = (process.env.KAFKA_BROKERS ?? "127.0.0.1:9092").split(",").map((b) => b.trim());

let admin: Admin | null = null;
let connecting: Promise<Admin> | null = null;

async function getAdmin(): Promise<Admin> {
  if (admin) return admin;
  if (!connecting) {
    const a = new Kafka({
      clientId: "reelzero-xray",
      brokers,
      logLevel: logLevel.NOTHING,
      connectionTimeout: 1500,
      requestTimeout: 2500,
      retry: { retries: 0 },
    }).admin();
    connecting = a
      .connect()
      .then(() => (admin = a))
      .finally(() => (connecting = null));
  }
  return connecting;
}

export async function kafkaLag(): Promise<KafkaLag[] | null> {
  try {
    const a = await getAdmin();
    const { groups } = await a.listGroups();
    const out: KafkaLag[] = [];
    const ends = new Map<string, Map<number, number>>();
    for (const { groupId } of groups) {
      if (groupId.startsWith("reelzero-xray")) continue;
      const offsets = await a.fetchOffsets({ groupId });
      for (const { topic, partitions } of offsets) {
        if (!ends.has(topic)) {
          const hw = await a.fetchTopicOffsets(topic);
          ends.set(topic, new Map(hw.map((p) => [p.partition, Number(p.high)])));
        }
        const high = ends.get(topic)!;
        let lag = 0;
        for (const p of partitions) {
          const committed = Number(p.offset);
          const end = high.get(p.partition) ?? 0;
          lag += committed < 0 ? end : Math.max(0, end - committed);
        }
        out.push({ group: groupId, topic, lag });
      }
    }
    return out.sort((x, y) => x.topic.localeCompare(y.topic));
  } catch {
    await admin?.disconnect().catch(() => {});
    admin = null;
    return null;
  }
}
