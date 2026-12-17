import { GATEWAY_VERSION } from "./config/limits";

export interface HealthPayload {
  status: "ok";
  version: string;
}

export function healthPayload(): HealthPayload {
  return { status: "ok", version: GATEWAY_VERSION };
}

export function healthResponse(): {
  statusCode: number;
  headers: Record<string, string>;
  body: string;
  isBase64Encoded: boolean;
} {
  return {
    statusCode: 200,
    headers: {
      "Content-Type": "application/json",
      "X-SP-Gateway-Version": GATEWAY_VERSION,
    },
    body: JSON.stringify(healthPayload()),
    isBase64Encoded: false,
  };
}

export const handler = async () => healthResponse();
