import { runTests } from "./harness.ts";
import "./signer.test.ts";
import "./errors.test.ts";
import "./scheduler.test.ts";
import "./retry.test.ts";
import "./config.test.ts";
import "./response.test.ts";
import "./adapters.test.ts";
import "./client.test.ts";

const result = await runTests();
if (result.failed > 0) {
  process.exit(1);
}
