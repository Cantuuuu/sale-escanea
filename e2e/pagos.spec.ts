import { expect, type FrameLocator, type Page, test } from "@playwright/test";
import { forgetPayer, openCustomerScreen, openMerchantScreen, pay, payManualQr } from "./sale";

test.describe.configure({ mode: "serial" });

const code = "7501000111206";
const returningPhone = `55${String(Date.now()).slice(-8)}`;

async function saveProduct(panel: FrameLocator) {
  await panel.getByLabel("Código de barras").fill(code);
  await panel.getByLabel("Nombre").fill("Pan de molde M5");
  await panel.getByLabel("Precio en pesos").fill("45.50");
  await panel.getByLabel("Existencias (opcional)").fill("");
  await panel.getByRole("button", { name: "Guardar producto", exact: true }).click();
  await expect(panel.getByRole("row", { name: /Pan de molde M5/ })).toBeVisible();
}

async function proposeCart(page: Page, phone?: string) {
  const customer = await openCustomerScreen(page, "escanea", phone);
  await customer.getByLabel("Código de barras").fill(code);
  await customer.getByRole("button", { name: "Agregar", exact: true }).click();
  await customer.getByRole("button", { name: /Seguir con \$/ }).click();
  const concept = page.getByText(/Escanea [A-Z2-9]{4} · 1 art\./);
  await expect(concept).toBeVisible();
  const folio = (await concept.textContent())?.match(/Escanea ([A-Z2-9]{4})/)?.[1];
  if (!folio) throw new Error("La propuesta no mostró el folio esperado.");
  return folio;
}

test("el resumen cuenta autocobro y pagos ajenos al módulo", async ({ page }) => {
  const owner = await page.context().newPage();
  let panel = await openMerchantScreen(owner, "escanea");
  await saveProduct(panel);

  await proposeCart(page);
  await pay(page);
  await payManualQr(owner, "0.01", "Mostrador M5");

  panel = await openMerchantScreen(owner, "escanea");
  await expect(
    panel.getByText("Si no aceptaste que Escanea vea todos tus cobros, aquí solo salen los suyos."),
  ).toBeVisible();
  await expect(
    panel.getByText("En la cuenta de prueba cada pago cuenta como $0.01."),
  ).toBeVisible();
  await panel.getByRole("button", { name: "30 días" }).click();
  await expect(panel.getByRole("button", { name: "30 días" })).toHaveAttribute(
    "aria-pressed",
    "true",
  );
  await expect(panel.locator("#stats-share")).toContainText("Autocobro:");
  await expect(async () => {
    await owner.reload();
    await expect(panel.locator("#stats-share")).toHaveText(/Autocobro: \d+% de tus cobros/);
    const text = await panel.locator("#stats-share").textContent();
    const share = Number(text?.match(/Autocobro: (\d+)%/)?.[1] ?? -1);
    expect(share).toBeGreaterThan(0);
    expect(share).toBeLessThan(100);
    await expect(panel.locator("#stats-points tr").first()).toBeVisible();
  }).toPass({ timeout: 30_000 });
});

test("dos pagos del mismo cliente cuentan como regreso y luego se olvidan", async ({ page }) => {
  const owner = await page.context().newPage();
  let panel = await openMerchantScreen(owner, "escanea");
  await saveProduct(panel);

  const browser = page.context().browser();
  if (!browser) throw new Error("No encontramos el navegador de prueba.");
  for (let i = 0; i < 2; i += 1) {
    const context = await browser.newContext({ baseURL: "http://localhost:8781" });
    const customer = await context.newPage();
    try {
      await proposeCart(customer, returningPhone);
      await pay(customer, { forgetAfter: false });
    } finally {
      await context.close();
    }
  }

  panel = await openMerchantScreen(owner, "escanea");
  await expect(async () => {
    await owner.reload();
    await expect(panel.locator("#stats-payers")).toHaveText("Clientes que regresan: 1 de 1 (100%)");
  }).toPass({ timeout: 30_000 });

  await forgetPayer(page, returningPhone);
  await expect(async () => {
    await owner.reload();
    await expect(panel.locator("#stats-payers")).toHaveText("Clientes que regresan: 0 de 0 (0%)");
  }).toPass({ timeout: 30_000 });
});

test("el dueño verifica el folio pagado y detiene uno sin pago", async ({ page }) => {
  const owner = await page.context().newPage();
  let panel = await openMerchantScreen(owner, "escanea");
  await saveProduct(panel);

  const paidFolio = await proposeCart(page);
  await pay(page);
  panel = await openMerchantScreen(owner, "escanea");
  const paidCard = panel.locator("article", { has: panel.getByText(`Folio ${paidFolio}`) });
  await expect(async () => {
    const salesLoaded = owner.waitForResponse(
      (response) => response.url().endsWith("/panel/sales") && response.ok(),
    );
    await owner.reload();
    await salesLoaded;
    await expect(paidCard).toBeVisible();
  }).toPass({ timeout: 30_000 });
  const cardFolio = (await paidCard.innerText()).match(/Folio ([A-Z2-9]{4})/)?.[1];
  if (!cardFolio) throw new Error("No encontramos el folio en la venta.");
  const folioInput = panel.getByLabel("Folio del comprobante");

  let releaseLookup!: () => void;
  let markLookupStarted!: () => void;
  const lookupStarted = new Promise<void>((resolve) => {
    markLookupStarted = resolve;
  });
  const lookupRelease = new Promise<void>((resolve) => {
    releaseLookup = resolve;
  });
  const lookupResponse = owner.waitForResponse(
    (response) =>
      response.request().method() === "GET" && response.url().endsWith(`/panel/exit/${cardFolio}`),
  );
  await owner.route("**/panel/exit/**", async (route) => {
    if (
      route.request().method() === "GET" &&
      route.request().url().endsWith(`/panel/exit/${cardFolio}`)
    ) {
      markLookupStarted();
      await lookupRelease;
    }
    await route.continue();
  });
  await folioInput.fill(cardFolio.toLowerCase());
  await panel.getByRole("button", { name: "Buscar", exact: true }).click();
  await lookupStarted;
  await folioInput.fill("ZZZZ");
  releaseLookup();
  await lookupResponse;
  await panel.locator("#exit-result").evaluate(
    () =>
      new Promise<void>((resolve) => {
        requestAnimationFrame(() => requestAnimationFrame(() => resolve()));
      }),
  );
  await expect(panel.getByRole("button", { name: "Marcar salida" })).toBeHidden();
  await owner.unroute("**/panel/exit/**");

  await folioInput.fill(cardFolio.toLowerCase());
  await panel.getByRole("button", { name: "Buscar", exact: true }).click();
  const exitStatus = panel.locator("#exit-status");
  await expect(exitStatus).toContainText("Pagado");
  await expect(panel.locator("#exit-lines")).toContainText("Pan de molde M5");
  const exitRequest = owner.waitForRequest(
    (request) => request.method() === "POST" && request.url().includes("/panel/exit/"),
  );
  await panel.getByRole("button", { name: "Marcar salida" }).click();
  expect(new URL((await exitRequest).url()).pathname).toBe(`/panel/exit/${cardFolio}`);
  await expect(exitStatus).toHaveText(/Ya salió a las \d{2}:\d{2}/);
  await expect(paidCard).toContainText(/Salió \d{2}:\d{2}/);

  const browser = page.context().browser();
  if (!browser) throw new Error("No encontramos el navegador de prueba.");
  const context = await browser.newContext({ baseURL: "http://localhost:8781" });
  const abandonedCustomer = await context.newPage();
  let unpaidFolio: string;
  try {
    unpaidFolio = await proposeCart(abandonedCustomer);
  } finally {
    await context.close();
  }

  await owner.reload();
  panel = owner.frameLocator("iframe");
  await panel.getByLabel("Folio del comprobante").fill(unpaidFolio);
  await panel.getByRole("button", { name: "Buscar", exact: true }).click();
  await expect(panel.locator("#exit-status")).toHaveText(
    "Sin pago confirmado. No lo dejes salir todavía.",
  );
});
