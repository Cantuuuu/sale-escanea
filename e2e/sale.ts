// Lo que hacen las personas en SALE antes y después de tu pantalla. Lo tuyo va en tus pruebas.
import { expect, type Page } from "@playwright/test";

const BOARD = "http://localhost:8780";
let counter = 0;
const payerPhones = new WeakMap<Page, string>();

/** Espera a que SALE dé de alta el módulo: una página abierta antes no lo muestra hasta recargarla. */
async function waitForModule(page: Page, module: string) {
  const qr = `ejemploqr${module}`;
  const isRegistered = async () => {
    const response = await page.request.get(`/api/q/${qr}`);
    return response.ok() && (await response.json()).module !== "";
  };
  await expect.poll(isRegistered, { timeout: 30_000 }).toBe(true);
  return qr;
}

/** El QR del comercio de ejemplo que abre el módulo. */
export async function openCustomerScreen(page: Page, module: string, phoneNumber?: string) {
  const qr = await waitForModule(page, module);
  await page.goto(`/p/q/${qr}`);
  counter += 1;
  const phoneInput = page.getByLabel("Tu número de celular");
  if (phoneNumber) await expect(phoneInput).toBeVisible();
  if (await phoneInput.isVisible()) {
    const phone =
      phoneNumber ?? `55${String(Date.now()).slice(-5)}${String(counter).padStart(3, "0")}`;
    await phoneInput.fill(phone);
    if (phoneNumber) await expect(phoneInput).toHaveValue(phoneNumber);
    payerPhones.set(page, phone);
    await page.getByRole("button", { name: "Continuar" }).click();
  }
  return page.frameLocator("iframe");
}

/** Confirma lo que propuso el módulo y lo acepta en el banco simulado. */
export async function pay(page: Page, { forgetAfter = true }: { forgetAfter?: boolean } = {}) {
  await page.getByRole("button", { name: "Mandar el cobro a mi banco" }).click();
  await expect(page.getByRole("heading", { name: "Acepta en la app de tu banco" })).toBeVisible();
  const response = await page.request.post(`${BOARD}/pagar-push`);
  expect(response.ok()).toBe(true);
  await expect(page.getByRole("heading", { name: /Ya pagaste/ })).toBeVisible({ timeout: 15_000 });
  const phone = payerPhones.get(page);
  if (forgetAfter && phone) await forgetPayer(page, phone);
}

export async function forgetPayer(page: Page, phone: string) {
  const response = await page.request.post(`${BOARD}/olvidar`, { form: { phone } });
  expect(response.ok()).toBe(true);
}

async function signInAsOwner(page: Page) {
  // Cinco entradas fallidas bloquean la cuenta; las correctas no cuentan.
  const response = await page.request.post("/api/merchant/login", {
    data: { email: "dueno@ejemplo.mx", password: "desarrollo" },
  });
  expect(response.ok()).toBe(true);
}

/** Entra como el dueño del comercio de ejemplo a la configuración del módulo. */
export async function openMerchantScreen(page: Page, module: string) {
  await signInAsOwner(page);
  await waitForModule(page, module);
  const productsLoaded = page.waitForResponse(
    (response) => response.url().endsWith("/panel/products") && response.ok(),
  );
  await page.goto(`/panel/modulos/${module}`);
  await productsLoaded;
  return page.frameLocator("iframe");
}

/** Entra a SALE Cobros como el dueño, que también cobra, y arma la cuenta con el módulo en su QR de ejemplo. */
export async function openTeamScreen(page: Page, module: string) {
  await signInAsOwner(page);
  const qr = await waitForModule(page, module);
  const { qrs } = await (await page.request.get("/api/merchant/qrs")).json();
  const point = qrs.find((one: { slug: string }) => one.slug === qr);
  // En una pestaña, SALE Cobros pide instalarla primero; las pruebas la usan ahí.
  await page.addInitScript(() => sessionStorage.setItem("cobros-en-el-navegador", ""));
  await page.goto(`/comercio/cobrar/modulo/${module}?qr=${point.id}`);
  return page.frameLocator("iframe");
}

/** Manda a su banco el cobro que armó la caja y lo acepta en el banco simulado. */
export async function payAsTeam(page: Page) {
  counter += 1;
  const phone = `56${String(Date.now()).slice(-5)}${String(counter).padStart(3, "0")}`;
  await page.getByLabel("Celular de tu cliente").fill(phone);
  await page.getByRole("checkbox", { name: /aceptó recibir este cobro/ }).check();
  await page.getByRole("button", { name: "Mandar a su banco" }).click();
  await expect(page.getByRole("heading", { name: "Esperando el pago" })).toBeVisible();
  const response = await page.request.post(`${BOARD}/pagar-push`);
  expect(response.ok()).toBe(true);
  await expect(page.getByRole("heading", { name: "Ya te pagaron" })).toBeVisible({
    timeout: 15_000,
  });
  await forgetPayer(page, phone);
}

/** Paga con el QR de CoDi desde SALE Cobros, sin proponer desde el módulo. */
export async function payManualQr(page: Page, amount: string, concept: string) {
  await signInAsOwner(page);
  const response = await page.request.get("/api/merchant/qrs");
  expect(response.ok()).toBe(true);
  const { qrs } = await response.json();
  const point = qrs.find((one: { slug: string }) => one.slug === "ejemploqrescanea");
  if (!point) throw new Error("No encontramos el QR de prueba.");

  await page.addInitScript(() => sessionStorage.setItem("cobros-en-el-navegador", ""));
  await page.goto(`/comercio/cobrar/monto?qr=${point.id}`);
  const amountInput = page.getByLabel("Monto en pesos");
  if (await amountInput.isEnabled()) {
    await amountInput.fill(amount);
  } else {
    await expect(amountInput).toHaveValue(amount);
  }
  await page.getByLabel("Concepto (opcional)").fill(concept);
  await page.getByRole("button", { name: /Seguir/ }).click();
  await page.getByRole("button", { name: "Enseñar QR de CoDi" }).click();
  await expect(page.locator('svg[aria-label="QR de CoDi del cobro"]')).toBeVisible();
  const payment = await page.request.post(`${BOARD}/pagar-qr`);
  expect(payment.ok()).toBe(true);
  await expect(page.getByRole("heading", { name: "Ya te pagaron" })).toBeVisible({
    timeout: 15_000,
  });
}

/** Abre sin marco la pantalla que está enseñando SALE y comprueba que nada se salga por un lado, del celular a la computadora. */
export async function expectFits(page: Page, loaded: string) {
  const url = await page.locator("iframe").getAttribute("src");
  await page.goto(String(url));
  await expect(page.getByText(loaded)).toBeVisible();
  for (const width of [320, 360, 820, 1280, 1440]) {
    await page.setViewportSize({ width, height: 800 });
    const content = await page.evaluate(() => document.documentElement.scrollWidth);
    expect(content, `a ${width} px`).toBeLessThanOrEqual(width);
  }
}
