export interface MockTopic {
  id: string;
  name: string;
  subscribers: number;
}

export const TOPICS: readonly MockTopic[] = [
  { id: "top_01", name: "Product updates", subscribers: 15_541 },
  { id: "top_02", name: "Offers", subscribers: 12_880 },
  { id: "top_03", name: "Tips", subscribers: 9_212 },
  { id: "top_04", name: "Events", subscribers: 4_120 },
];

const change = new Map<string, number>();

export const isTopic = (name: string) => TOPICS.some((t) => t.name === name);

export const subscribersOf = (name: string) =>
  (TOPICS.find((t) => t.name === name)?.subscribers ?? 0) + (change.get(name) ?? 0);

export function changeSubscribers(name: string, by: number) {
  change.set(name, (change.get(name) ?? 0) + by);
}

export const suppressedOn = (subscribers: number) => Math.round(subscribers * 0.0138);

export const resetSubscribers = () => change.clear();
