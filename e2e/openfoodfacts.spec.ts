import { expect, type FrameLocator, type Locator, test } from "@playwright/test";
import { openCustomerScreen, openMerchantScreen, openTeamScreen } from "./sale";

const photoCode = "7501000111206";
const unknownCode = "0000000000000";

async function removeProductIfPresent(panel: FrameLocator, code: string) {
  const row = panel.locator("#products tr").filter({ hasText: code });
  if ((await row.count()) === 0) return;
  await row.getByRole("button", { name: "Borrar" }).click();
  await expect(row).toHaveCount(0);
}

async function expectProductNameFits(line: Locator) {
  const nameLines = await line.locator("strong").evaluate((element) => {
    const range = document.createRange();
    range.selectNodeContents(element);
    return range.getClientRects().length;
  });
  expect(nameLines).toBeLessThanOrEqual(2);
  const controlsBelowName = await line.evaluate((item) => {
    const info = item.querySelector(".line-info");
    const controls = item.querySelector(".line-controls");
    return (
      info instanceof HTMLElement &&
      controls instanceof HTMLElement &&
      controls.getBoundingClientRect().top >= info.getBoundingClientRect().bottom
    );
  });
  expect(controlsBelowName).toBe(true);
}

test("el comercio puede usar una foto de Open Food Facts en cliente y caja", async ({ page }) => {
  test.setTimeout(60_000);
  const owner = await page.context().newPage();
  const panel = await openMerchantScreen(owner, "escanea");
  await removeProductIfPresent(panel, photoCode);

  await expect(panel.getByLabel("Usar la foto de Open Food Facts")).toBeHidden();
  await expect(panel.getByLabel("Quitar foto")).toBeHidden();

  const codeInput = panel.getByLabel("Código de barras");
  await codeInput.fill(photoCode);
  await codeInput.press("Tab");
  await expect(panel.locator("#lookup-note")).toHaveText("Sugerencia de Open Food Facts · Bimbo", {
    timeout: 20_000,
  });
  await expect(panel.getByLabel("Nombre")).toHaveValue("Pan de molde blanco de harina de trigo");
  await expect(panel.getByLabel("Usar la foto de Open Food Facts")).toBeChecked();
  await panel.getByLabel("Precio en pesos").fill("45.50");
  await panel.getByLabel("Existencias (opcional)").fill("10");
  await panel.getByRole("button", { name: "Guardar producto" }).click();

  const product = panel.getByRole("row", { name: /Pan de molde blanco de harina de trigo/ });
  await expect(product).toContainText("Foto de Open Food Facts, CC BY-SA 3.0", {
    timeout: 25_000,
  });
  await expect(product).toContainText(`https://world.openfoodfacts.org/product/${photoCode}`);
  await expect(product.locator(".photo-source a")).toHaveCount(0);
  await expect
    .poll(() => product.locator("img").evaluate((image: HTMLImageElement) => image.naturalWidth), {
      timeout: 20_000,
    })
    .toBeGreaterThan(0);

  await page.setViewportSize({ width: 390, height: 844 });
  const customer = await openCustomerScreen(page, "escanea");
  await customer.getByLabel("Código de barras").fill(photoCode);
  await customer.getByRole("button", { name: "Agregar", exact: true }).click();
  await expect(
    customer.getByText("Fotos de Open Food Facts, CC BY-SA 3.0.", { exact: true }),
  ).toBeVisible();
  await expect(customer.locator("#cart img")).toHaveCount(1);
  await expect
    .poll(
      () => customer.locator("#cart img").evaluate((image: HTMLImageElement) => image.naturalWidth),
      {
        timeout: 20_000,
      },
    )
    .toBeGreaterThan(0);
  await expect(customer.locator(".photo-credit a")).toHaveCount(0);
  await expectProductNameFits(customer.locator("#cart li"));

  const cashierPage = await page.context().newPage();
  await cashierPage.setViewportSize({ width: 390, height: 844 });
  const team = await openTeamScreen(cashierPage, "escanea");
  await team.getByLabel("Código de barras o QR del carrito").fill(photoCode);
  await team.getByLabel("Código de barras o QR del carrito").press("Enter");
  await expect(team.getByRole("button", { name: "Seguir con $45.50" })).toBeEnabled();
  await expect(
    team.getByText("Fotos de Open Food Facts, CC BY-SA 3.0.", { exact: true }),
  ).toBeVisible();
  await expect(team.locator(".photo-credit a")).toHaveCount(0);
  await expect(team.locator("#cart img")).toHaveCount(1);
  await expect
    .poll(
      () => team.locator("#cart img").evaluate((image: HTMLImageElement) => image.naturalWidth),
      {
        timeout: 20_000,
      },
    )
    .toBeGreaterThan(0);
  await expectProductNameFits(team.locator("#cart li"));
});

test("el comercio puede dar de alta manualmente un código que Open Food Facts no conoce", async ({
  page,
}) => {
  test.setTimeout(45_000);
  const owner = await page.context().newPage();
  const panel = await openMerchantScreen(owner, "escanea");
  await removeProductIfPresent(panel, photoCode);
  await removeProductIfPresent(panel, unknownCode);

  const codeInput = panel.getByLabel("Código de barras");
  await codeInput.fill(photoCode);
  await codeInput.press("Tab");
  await expect(panel.getByLabel("Nombre")).toHaveValue("Pan de molde blanco de harina de trigo", {
    timeout: 20_000,
  });

  await codeInput.fill(unknownCode);
  await codeInput.press("Tab");
  await expect(panel.locator("#lookup-note")).toHaveText(
    "Open Food Facts no conoce este código. Escribe el nombre.",
    { timeout: 20_000 },
  );
  await expect(panel.getByLabel("Nombre")).toHaveValue("");
  await expect(panel.getByLabel("Nombre")).toBeEnabled();
  await panel.getByLabel("Nombre").fill("Producto manual");
  await panel.getByLabel("Precio en pesos").fill("12.00");
  await panel.getByRole("button", { name: "Guardar producto" }).click();
  await expect(panel.getByRole("row", { name: /Producto manual/ })).toBeVisible();
});
