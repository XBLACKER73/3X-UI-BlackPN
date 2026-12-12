#!/usr/bin/env node
/**
 * Brew MCP client (project-local, developer tool).
 *
 * Connects to Brew's remote MCP endpoint with an API key, discovers the tool
 * schemas, checks the connection scope and the brand readiness, then saves ONE
 * on-brand welcome email draft and polls it until Brew has finished generating.
 *
 * It never sends, publishes or activates anything: the only write it makes is
 * one email design (a draft) that you review in Brew.
 *
 * Usage:
 *   $env:BREW_API_KEY = "brew_..."   # from Brew: Settings -> API
 *   node tools/brew-mcp/create-welcome-draft.mjs
 *
 * Optional environment variables:
 *   BREW_MCP_URL         default https://brew.new/api/mcp
 *   BREW_BRAND_ID        pick a brand on a multi-brand key (default: first)
 *   BREW_WELCOME_PROMPT  override the design prompt
 *   BREW_POLL_TIMEOUT_MS generation wait budget (default 180000)
 */

import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { StreamableHTTPClientTransport } from "@modelcontextprotocol/sdk/client/streamableHttp.js";

const MCP_URL = process.env.BREW_MCP_URL?.trim() || "https://brew.new/api/mcp";
const POLL_INTERVAL_MS = 4_000;
const POLL_TIMEOUT_MS = Number(process.env.BREW_POLL_TIMEOUT_MS ?? 180_000);
const BRAND_READY_TIMEOUT_MS = 60_000;

const REQUIRED_TOOLS = [
  "get_brew_capabilities",
  "list_brands",
  "get_brand",
  "create_email",
  "get_email",
];

const DEFAULT_PROMPT = [
  "Write a short, friendly welcome email for a new customer.",
  "Open with a warm one-line welcome, then explain in one short paragraph what",
  "they can do next. Keep the tone on-brand and plain. Add exactly one button",
  'that says "Get started". Do not add prices, discounts or legal text.',
].join(" ");

const log = (message) => console.log(`[brew] ${message}`);

function fail(message) {
  console.error(`[brew] ERROR: ${message}`);
  process.exit(1);
}

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

function firstLine(error) {
  return String(error?.message ?? error).split("\n")[0];
}

/** Read the JSON payload out of an MCP tool result. */
function payloadOf(result) {
  const text = (result?.content ?? [])
    .filter((item) => item?.type === "text" && typeof item.text === "string")
    .map((item) => item.text)
    .join("\n");

  if (!text) {
    if (result?.structuredContent) return result.structuredContent;
    throw new Error("Tool returned no readable content.");
  }
  try {
    return JSON.parse(text);
  } catch {
    return { text };
  }
}

async function callTool(client, name, args = {}) {
  const result = await client.callTool({ name, arguments: args });
  const payload = payloadOf(result);
  if (result?.isError) {
    throw new Error(`${name} failed: ${JSON.stringify(payload).slice(0, 800)}`);
  }
  return payload;
}

/** create_email and get_email report generation with status/state words. */
function generationState(payload) {
  const value =
    payload?.status ??
    payload?.state ??
    payload?.email?.status ??
    payload?.generation?.status ??
    payload?.run?.status;
  return typeof value === "string" ? value.toLowerCase() : "";
}

function reviewLink(payload) {
  const links = payload?.links ?? payload?.email?.links ?? {};
  const candidates = [
    links.openInBrew,
    links.open_in_brew,
    links.review,
    links.editor,
    payload?.openInBrew,
    payload?.url,
  ].filter((value) => typeof value === "string" && value.startsWith("http"));
  return candidates[0] ?? null;
}

/** Poll get_email until the generation run of one design finishes. */
async function waitForReady(client, brandArgs, payload, label) {
  const emailId = payload?.emailId ?? payload?.email?.emailId;
  if (!emailId) throw new Error(`${label} returned no emailId.`);

  const runId = payload?.runId ?? payload?.run?.runId;
  const deadline = Date.now() + POLL_TIMEOUT_MS;
  let current = payload;
  let state = generationState(current);

  while (state !== "ready" && state !== "failed" && state !== "error") {
    if (Date.now() > deadline) {
      throw new Error(
        `Generation did not finish within ${Math.round(POLL_TIMEOUT_MS / 1000)}s ` +
          `(last status: ${state || "unknown"}). The draft ${emailId} still exists in Brew.`,
      );
    }
    log(`generation status "${state || "unknown"}"; polling get_email in ${POLL_INTERVAL_MS} ms`);
    await sleep(POLL_INTERVAL_MS);
    const args = brandArgs({ emailId });
    if (runId) args.runId = runId;
    current = await callTool(client, "get_email", args);
    state = generationState(current);
  }

  if (state === "failed" || state === "error") {
    throw new Error(
      `Brew could not generate the design: ${JSON.stringify(current).slice(0, 800)}`,
    );
  }
  return { emailId, runId, email: current };
}

async function main() {
  const apiKey = process.env.BREW_API_KEY?.trim();
  if (!apiKey) {
    fail(
      "BREW_API_KEY is not set. Create a key in Brew (Settings -> API) and set it in the environment.",
    );
  }

  const transport = new StreamableHTTPClientTransport(new URL(MCP_URL), {
    requestInit: { headers: { Authorization: `Bearer ${apiKey}` } },
  });
  const client = new Client({ name: "3x-ui-brew-mcp", version: "1.0.0" });

  try {
    log(`connecting to ${MCP_URL}`);
    await client.connect(transport);

    // 1. Discover the tool schemas this connection exposes.
    const { tools = [] } = await client.listTools();
    const names = tools.map((tool) => tool.name);
    log(`connection exposes ${names.length} tools`);
    const missing = REQUIRED_TOOLS.filter((name) => !names.includes(name));
    if (missing.length > 0) {
      throw new Error(`connection is missing required tools: ${missing.join(", ")}`);
    }

    // 2. Check connection capabilities (scope: one brand, several, organization).
    const capabilities = await callTool(client, "get_brew_capabilities");
    const scope = [
      capabilities?.scope,
      capabilities?.connection?.scope,
      capabilities?.connection?.type,
      capabilities?.connection?.brandScope,
    ].find((value) => typeof value === "string");
    log(`capabilities: scope=${scope ?? "unknown"}`);

    // 3. Resolve the brand. A multi-brand or organization connection needs
    // brand_id on every brand-scoped tool; a brand connection refuses it.
    const brandsResult = await callTool(client, "list_brands");
    const brandList = Array.isArray(brandsResult)
      ? brandsResult
      : (brandsResult?.brands ?? brandsResult?.data ?? []);
    const wantedBrand = process.env.BREW_BRAND_ID?.trim();
    const chosenBrand = wantedBrand
      ? brandList.find((item) => (item.brandId ?? item.id) === wantedBrand)
      : brandList[0];
    if (wantedBrand && !chosenBrand) {
      throw new Error(`BREW_BRAND_ID ${wantedBrand} is not on this connection.`);
    }
    const brandId = chosenBrand ? (chosenBrand.brandId ?? chosenBrand.id) : null;
    if (brandList.length > 0) {
      log(
        `brands: ${brandList
          .map((item) => `${item.name ?? "unnamed"} (${item.brandId ?? item.id})`)
          .join(", ")}`,
      );
    }

    let needsBrandId = false;
    const brandArgs = (extra = {}) =>
      needsBrandId && brandId ? { brand_id: brandId, ...extra } : extra;

    const readBrand = async () => {
      if (!needsBrandId) {
        try {
          return await callTool(client, "get_brand", {});
        } catch (error) {
          if (!brandId) throw error;
          needsBrandId = true;
          log(`connection needs brand_id: ${firstLine(error)}`);
        }
      }
      return await callTool(client, "get_brand", { brand_id: brandId });
    };

    // 4. Wait until Brew has finished extracting the brand.
    const brandDeadline = Date.now() + BRAND_READY_TIMEOUT_MS;
    let brand = await readBrand();
    while (brand?.ready !== true) {
      if (Date.now() > brandDeadline) {
        throw new Error(
          `Brand ${brandId ?? ""} is not ready (status: ${brand?.status ?? "unknown"}). ` +
            "Finish the brand setup in Brew, then run this again.",
        );
      }
      log(`brand "${brand?.name ?? brandId ?? "?"}" is not ready yet; checking again`);
      await sleep(POLL_INTERVAL_MS);
      brand = await readBrand();
    }
    log(`brand ready: ${brand?.name ?? brandId ?? "bound brand"}`);

    // 5. Create ONE draft design. This is the only write the client makes.
    const prompt = process.env.BREW_WELCOME_PROMPT?.trim() || DEFAULT_PROMPT;
    log("create_email: saving one welcome email draft");
    const created = await callTool(
      client,
      "create_email",
      brandArgs({ prompt, groupName: "3X-UI" }),
    );
    const { emailId, email } = await waitForReady(client, brandArgs, created, "create_email");

    const link = reviewLink(email) ?? reviewLink(created);
    const finalState = generationState(email) || generationState(created);

    console.log("");
    console.log(
      JSON.stringify(
        {
          emailId,
          status: finalState,
          brandId,
          title: email?.title ?? email?.email?.title ?? null,
          reviewLink: link,
          sent: false,
          published: false,
        },
        null,
        2,
      ),
    );
    if (link) {
      log(`open the draft in Brew: ${link}`);
    } else {
      log("no review link in the response; open the design in Brew -> Emails.");
    }
  } finally {
    await client.close().catch(() => {});
  }
}

main().catch((error) => fail(firstLine(error)));