import { expect, type FrameLocator, type Request, test } from "@playwright/test";
import {
  expectFits,
  openCustomerScreen,
  openMerchantScreen,
  openTeamScreen,
  payAsTeam,
} from "./sale";

const panCode = "7501000111206";
const beerCode = "96385074";
const screenshotDir = "/home/ubuntu/escanea-lab";

async function saveProduct(
  panel: FrameLocator,
  {
    code,
    name,
    price,
    stock,
    restricted = false,
  }: {
    code: string;
    name: string;
    price: string;
    stock: string;
    restricted?: boolean;
  },
) {
  await panel.getByLabel("Código de barras").fill(code);
  await panel.getByLabel("Nombre").fill(name);
  await panel.getByLabel("Precio en pesos").fill(price);
  await panel.getByLabel("Existencias (opcional)").fill(stock);
  if (restricted) await panel.getByLabel("Solo en caja").check();
  await panel.getByRole("button", { name: "Guardar producto", exact: true }).click();
  await expect(panel.getByRole("row", { name: new RegExp(name) })).toBeVisible();
}

test("la caja aplica su descuento y cobra productos restringidos", async ({ page }) => {
  const owner = await page.context().newPage();
  const panel = await openMerchantScreen(owner, "escanea");
  const discountInput = panel.getByLabel(/Porcentajes/);
  await discountInput.fill("10");
  await panel.getByRole("button", { name: "Guardar descuentos" }).click();
  await expect(discountInput).toHaveValue("10");
  await saveProduct(panel, { code: panCode, name: "Pan de molde", price: "45.50", stock: "10" });
  await saveProduct(panel, {
    code: beerCode,
    name: "Cerveza",
    price: "30.00",
    stock: "5",
    restricted: true,
  });

  const cashier = await openTeamScreen(page, "escanea");
  const input = cashier.getByLabel("Código de barras o QR del carrito");
  await input.fill(panCode);
  await input.press("Enter");
  await expect(cashier.getByText("Pan de molde", { exact: true })).toBeVisible();
  await expect(input).toBeFocused();
  await cashier.getByRole("button", { name: "Agregar una unidad de Pan de molde" }).click();

  await input.fill(beerCode);
  await input.press("Enter");
  await expect(cashier.getByText("Solo en caja", { exact: true })).toBeVisible();
  await expect(input).toBeFocused();
  await cashier.getByRole("button", { name: "10%", exact: true }).click();
  const continueButton = cashier.getByRole("button", { name: "Seguir con $108.90" });
  await expect(continueButton).toBeEnabled();
  await cashier.locator("body").screenshot({ path: `${screenshotDir}/team-cart-discount.png` });
  await continueButton.click();

  const concept = page.getByText(/Escanea [A-Z2-9]{4} · 3 art\. · -10%/);
  await expect(concept).toBeVisible();
  await expect(page.getByText("$108.90", { exact: true })).toBeVisible();
  const folio = (await concept.textContent())?.match(/Escanea ([A-Z2-9]{4})/)?.[1];
  if (!folio) throw new Error("SALE no mostró el folio de caja.");
  await payAsTeam(page);

  const updatedPanel = await openMerchantScreen(owner, "escanea");
  const saleCard = updatedPanel.locator("article", {
    has: updatedPanel.getByText(`Folio ${folio}`),
  });
  await expect(saleCard).toBeVisible({ timeout: 15_000 });
  await expect(saleCard).toContainText("Caja");
  await expect(saleCard).toContainText("Descuento 10%");
  await expect(saleCard).toContainText("Subtotal $121.00");
  await expect(saleCard).toContainText("Total: $108.90");
  await expect(updatedPanel.getByRole("row", { name: /Pan de molde/ })).toContainText("8");
  await expect(updatedPanel.getByRole("row", { name: /Cerveza/ })).toContainText("4");
});

test("la caja procesa las lecturas rápidas en orden", async ({ page }) => {
  const owner = await page.context().newPage();
  const panel = await openMerchantScreen(owner, "escanea");
  await saveProduct(panel, { code: panCode, name: "Pan de molde", price: "45.50", stock: "10" });
  await saveProduct(panel, { code: beerCode, name: "Cerveza", price: "30.00", stock: "5" });

  const cashier = await openTeamScreen(page, "escanea");
  await cashier.locator("body").evaluate((body, code) => {
    const installId = body.dataset.installId;
    sessionStorage.setItem(
      `escanea:team-cart:${installId}`,
      JSON.stringify([{ code, name: "Pan de molde", unit_cents: 4550, qty: 1, restricted: false }]),
    );
  }, panCode);
  let releaseRestore = () => {};
  let signalRestore = () => {};
  let restoreRequest: Request | undefined;
  const restoreGate = new Promise<void>((resolve) => {
    releaseRestore = resolve;
  });
  const restoreStarted = new Promise<void>((resolve) => {
    signalRestore = resolve;
  });
  let holdRestore = true;
  let releaseBeer = () => {};
  let signalBeer = () => {};
  const beerGate = new Promise<void>((resolve) => {
    releaseBeer = resolve;
  });
  const beerStarted = new Promise<void>((resolve) => {
    signalBeer = resolve;
  });
  let holdBeer = true;
  await page.route("**/team/quote", async (route) => {
    if (holdRestore) {
      holdRestore = false;
      restoreRequest = route.request();
      signalRestore();
      await restoreGate;
    } else if (holdBeer) {
      holdBeer = false;
      signalBeer();
      await beerGate;
    }
    await route.continue();
  });
  await page.reload();
  await cashier.locator("#code").waitFor();
  await restoreStarted;
  const restored = page.waitForResponse((response) => response.request() === restoreRequest);

  const input = cashier.getByLabel("Código de barras o QR del carrito");
  try {
    await input.fill(beerCode);
    await input.press("Enter");
    await beerStarted;
    await input.fill(`ESC1:${panCode}*2`);
    await input.press("Enter");
    releaseBeer();
    await expect(cashier.locator("#cart li")).toHaveCount(1);
    await expect(cashier.locator("#cart li span")).toHaveText("2");
    await expect(cashier.getByText("Cerveza", { exact: true })).toHaveCount(0);
  } finally {
    releaseBeer();
    releaseRestore();
  }

  await restored;
  await cashier
    .locator("body")
    .evaluate(
      () =>
        new Promise<void>((resolve) =>
          requestAnimationFrame(() => requestAnimationFrame(() => resolve())),
        ),
    );
  await expect(cashier.locator("#cart li")).toHaveCount(1);
  await expect(cashier.locator("#cart li")).toContainText("Pan de molde");
  await expect(cashier.locator("#cart li span")).toHaveText("2");
  await expect(cashier.getByText("Cerveza", { exact: true })).toHaveCount(0);
});

test("el cliente puede pasar su carrito a caja con un QR", async ({ page }) => {
  const owner = await page.context().newPage();
  const panel = await openMerchantScreen(owner, "escanea");
  await saveProduct(panel, { code: panCode, name: "Pan de molde", price: "45.50", stock: "10" });

  const customer = await openCustomerScreen(page, "escanea");
  await customer.getByLabel("Código de barras").fill(panCode);
  await customer.getByRole("button", { name: "Agregar", exact: true }).click();
  await customer.getByRole("button", { name: "Agregar una unidad de Pan de molde" }).click();
  await customer.getByRole("button", { name: "Pasar a caja", exact: true }).click();
  const qr = customer.locator("svg#cart-qr");
  await expect(qr).toBeVisible();
  const payload = await qr.getAttribute("data-payload");
  expect(payload).toBe(`ESC1:${panCode}*2`);
  await customer.getByRole("button", { name: "Ocultar QR" }).click();
  await expect(qr).toBeHidden();
  await customer.getByRole("button", { name: "Pasar a caja", exact: true }).click();
  await expect(qr).toBeVisible();
  await customer.getByRole("button", { name: "Quitar Pan de molde" }).click();
  await expect(qr).toBeHidden();

  await customer.getByLabel("Código de barras").fill(panCode);
  await customer.getByRole("button", { name: "Agregar", exact: true }).click();
  await customer.getByRole("button", { name: "Agregar una unidad de Pan de molde" }).click();
  await customer.getByRole("button", { name: "Pasar a caja", exact: true }).click();
  await expect(qr).toBeVisible();
  await expect(qr).toHaveAttribute("data-payload", `ESC1:${panCode}*2`);
  await customer.locator("body").screenshot({ path: `${screenshotDir}/customer-cart-qr.png` });

  const cashierPage = await page.context().newPage();
  const cashier = await openTeamScreen(cashierPage, "escanea");
  const input = cashier.getByLabel("Código de barras o QR del carrito");
  await input.fill(String(payload));
  await input.press("Enter");
  await expect(cashier.locator("#cart li")).toContainText("Pan de molde");
  await expect(cashier.locator("#cart li span")).toHaveText("2");
  await expect(cashier.getByRole("button", { name: "Seguir con $91.00" })).toBeEnabled();
});

test("la pantalla de caja cabe en todos los anchos", async ({ page }) => {
  await openTeamScreen(page, "escanea");
  await expectFits(page, "Arma la cuenta");
});
