import { loadConfig, type GatewayConfig } from "./config/env";
import { SUPPORTED_METHODS } from "./config/limits";
import { newRequestId } from "./utils/crypto";

export interface CapabilitiesPayload {
  protocolVersion: string;
  maxRequestBytes: number;
  maxResponseBytes: number;
  supportedMethods: string[];
  legacyEnabled: boolean;
}

export function capabilitiesPayload(config: GatewayConfig): CapabilitiesPayload {
  return {
    protocolVersion: config.protocolVersion,
    maxRequestBytes: config.maxRequestBytes,
    maxResponseBytes: config.maxResponseBytes,
    supportedMethods: [...SUPPORTED_METHODS],
    legacyEnabled: config.legacyEnabled,
  };
}

export function capabilitiesResponse(config: GatewayConfig): {
  statusCode: number;
  headers: Record<string, string>;
  body: string;
  isBase64Encoded: boolean;
} {
  return {
    statusCode: 200,
    headers: {
      "Content-Type": "application/json",
      "X-SP-Request-Id": newRequestId(),
      "X-SP-Gateway-Version": config.gatewayVersion,
    },
    body: JSON.stringify(capabilitiesPayload(config)),
    isBase64Encoded: false,
  };
}

export const handler = async () => capabilitiesResponse(loadConfig());
