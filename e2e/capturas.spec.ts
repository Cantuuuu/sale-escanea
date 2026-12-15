// Takes the README screenshots: `make capturas`, with `make dev` running.
// `make capturas` empties the module's local data first, so it never runs with `make e2e`.
import { mkdir } from "node:fs/promises";
import { resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { expect, type FrameLocator, type Page, test } from "@playwright/test";
import { openCustomerScreen, openMerchantScreen, openTeamScreen, pay, payAsTeam } from "./sale";

test.skip(!process.env.CAPTURAS, "Solo con make capturas");

const shotsDirectory = fileURLToPath(new URL("../docs/capturas", import.meta.url));
const narrow = { width: 390, height: 844 };

const catalog = [
  { code: "7501055363056", name: "Refresco 600 ml", price: "22.00", stock: "24" },
  { code: "7501000111206", name: "Pan de molde", price: "45.50", stock: "10" },
  { code: "7501030001003", name: "Galletas surtidas", price: "18.50", stock: "36" },
  { code: "7501000222308", name: "Leche entera 1 L", price: "29.00", stock: "2" },
];

async function saveProduct(panel: FrameLocator, product: (typeof catalog)[number]) {
  await panel.getByLabel("Código de barras").fill(product.code);
  await panel.getByLabel("Nombre").fill(product.name);
  await panel.getByLabel("Precio en pesos").fill(product.price);
  await panel.getByLabel("Existencias (opcional)").fill(product.stock);
  await panel.getByRole("button", { name: "Guardar producto", exact: true }).click();
  await expect(panel.getByRole("row", { name: new RegExp(product.name) })).toBeVisible();
}

/** Opens the screen SALE is framing on its own page, so the screenshot shows all of it. */
/** SALE's frame gives the customer and team screens their margin; outside it, add the same one. */
const frameMargin = (page: Page) =>
  page.evaluate(() => {
    if (!document.body.classList.contains("merchant")) document.body.style.padding = "16px 20px";
  });

async function unframe(page: Page, width: number) {
  const url = await page.locator("iframe").getAttribute("src");
  await page.goto(String(url));
  await page.setViewportSize({ width, height: narrow.height });
  await frameMargin(page);
}

/** A window as tall as the page, so sticky buttons stay where they belong instead of over other fields. */
async function capture(page: Page, name: string) {
  const width = page.viewportSize()?.width ?? narrow.width;
  const height = await page.evaluate(() => document.documentElement.scrollHeight);
  await page.setViewportSize({ width, height });
  await page.screenshot({ path: resolve(shotsDirectory, `${name}.png`), animations: "disabled" });
}

async function newPage(browser: import("@playwright/test").Browser) {
  return (await browser.newContext({ viewport: narrow })).newPage();
}

test("capturas para el README", async ({ browser }) => {
  test.setTimeout(180_000);
  await mkdir(shotsDirectory, { recursive: true });

  const owner = await newPage(browser);
  const panel = await openMerchantScreen(owner, "escanea");
  const discounts = panel.getByLabel(/Porcentajes/);
  await discounts.fill("10, 15");
  await panel.getByRole("button", { name: "Guardar descuentos" }).click();
  await expect(discounts).toHaveValue("10, 15");
  for (const product of catalog) await saveProduct(panel, product);

  // Two paid carts, one from a phone and one at the till, so the panel has sales to show.
  const paidShopper = await newPage(browser);
  const paidCustomer = await openCustomerScreen(paidShopper, "escanea");
  for (const { code, name } of catalog.slice(0, 2)) {
    await paidCustomer.getByLabel("Código de barras").fill(code);
    await paidCustomer.getByRole("button", { name: "Agregar", exact: true }).click();
    await expect(paidCustomer.getByText(name, { exact: true })).toBeVisible();
  }
  await paidCustomer.getByRole("button", { name: /Seguir con \$/ }).click();
  await pay(paidShopper);

  const paidTill = await newPage(browser);
  const paidCashier = await openTeamScreen(paidTill, "escanea");
  const paidInput = paidCashier.getByLabel("Código de barras o QR del carrito");
  for (const { code, name } of catalog.slice(1, 4)) {
    await paidInput.fill(code);
    await paidInput.press("Enter");
    await expect(paidCashier.getByText(name, { exact: true })).toBeVisible();
  }
  await paidCashier.getByRole("button", { name: "10%", exact: true }).click();
  await paidCashier.getByRole("button", { name: /Seguir con \$/ }).click();
  await payAsTeam(paidTill);

  const shopper = await newPage(browser);
  await openCustomerScreen(shopper, "escanea");
  await unframe(shopper, narrow.width);
  for (const { code, name } of catalog.slice(0, 3)) {
    await shopper.getByLabel("Código de barras").fill(code);
    await shopper.getByRole("button", { name: "Agregar", exact: true }).click();
    await expect(shopper.getByText(name, { exact: true })).toBeVisible();
  }
  await shopper.getByRole("button", { name: "Agregar una unidad de Pan de molde" }).click();
  await expect(shopper.getByRole("button", { name: /Seguir con \$/ })).toBeEnabled();
  await capture(shopper, "cliente-390");

  const till = await newPage(browser);
  await openTeamScreen(till, "escanea");
  await unframe(till, narrow.width);
  const input = till.getByLabel("Código de barras o QR del carrito");
  for (const { code, name } of catalog.slice(0, 2)) {
    await input.fill(code);
    await input.press("Enter");
    await expect(till.getByText(name, { exact: true })).toBeVisible();
  }
  await till.getByRole("button", { name: "10%", exact: true }).click();
  await expect(till.getByRole("button", { name: /Seguir con \$/ })).toBeEnabled();
  await capture(till, "equipo-390");

  for (const width of [390, 1280]) {
    const page = await newPage(browser);
    await openMerchantScreen(page, "escanea");
    await unframe(page, width);
    await expect(page.getByRole("row", { name: /Pan de molde/ })).toBeVisible();
    await expect(page.getByText(/Todavía no hay cobros/)).toBeHidden();
    await capture(page, `comercio-${width}`);
  }
});
