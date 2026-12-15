// Takes the README screenshots: `make capturas`, with `make dev` running.
// It saves demo products in the example store's catalog, so it never runs with `make e2e`.
import { expect, type FrameLocator, type Page, test } from "@playwright/test";
import { openCustomerScreen, openMerchantScreen, openTeamScreen } from "./sale";

test.skip(!process.env.CAPTURAS, "Solo con make capturas");

const shots = "../docs/capturas";
const narrow = { width: 390, height: 844 };
const wide = { width: 1280, height: 800 };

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

const capture = (page: Page, name: string) =>
  page.locator("iframe").screenshot({ path: `${shots}/${name}.png`, animations: "disabled" });

test("capturas para el README", async ({ browser }) => {
  const owner = await (await browser.newContext({ viewport: narrow })).newPage();
  const panel = await openMerchantScreen(owner, "escanea");
  const discounts = panel.getByLabel(/Porcentajes/);
  await discounts.fill("10, 15");
  await panel.getByRole("button", { name: "Guardar descuentos" }).click();
  await expect(discounts).toHaveValue("10, 15");
  for (const product of catalog) await saveProduct(panel, product);
  await capture(owner, "comercio-390");

  const wideOwner = await (await browser.newContext({ viewport: wide })).newPage();
  const widePanel = await openMerchantScreen(wideOwner, "escanea");
  await expect(widePanel.getByRole("row", { name: /Pan de molde/ })).toBeVisible();
  await capture(wideOwner, "comercio-1280");

  const shopper = await (await browser.newContext({ viewport: narrow })).newPage();
  const customer = await openCustomerScreen(shopper, "escanea");
  for (const { code, name } of catalog.slice(0, 3)) {
    await customer.getByLabel("Código de barras").fill(code);
    await customer.getByRole("button", { name: "Agregar", exact: true }).click();
    await expect(customer.getByText(name, { exact: true })).toBeVisible();
  }
  await customer.getByRole("button", { name: "Agregar una unidad de Pan de molde" }).click();
  await expect(customer.getByRole("button", { name: /Seguir con \$/ })).toBeEnabled();
  await capture(shopper, "cliente-390");

  const cashierPage = await (await browser.newContext({ viewport: narrow })).newPage();
  const cashier = await openTeamScreen(cashierPage, "escanea");
  const input = cashier.getByLabel("Código de barras o QR del carrito");
  for (const { code, name } of catalog.slice(0, 2)) {
    await input.fill(code);
    await input.press("Enter");
    await expect(cashier.getByText(name, { exact: true })).toBeVisible();
  }
  await cashier.getByRole("button", { name: "10%", exact: true }).click();
  await expect(cashier.getByRole("button", { name: /Seguir con \$/ })).toBeEnabled();
  await capture(cashierPage, "equipo-390");
});
