import path from "node:path";
import { fileURLToPath } from "node:url";
import { expect, type Page, test } from "@playwright/test";
import { openCustomerScreen, openMerchantScreen, pay } from "./sale";

const code = "7501000111206";
const videoFixture = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "fixtures/pan.y4m");

test.use({
  launchOptions: {
    args: [
      "--use-fake-device-for-media-stream",
      "--use-fake-ui-for-media-stream",
      `--use-file-for-fake-video-capture=${videoFixture}`,
    ],
  },
});

async function addProduct(page: Page) {
  const panel = await openMerchantScreen(page, "escanea");
  await panel.getByLabel("Código de barras").fill(code);
  await panel.getByLabel("Nombre").fill("Pan de molde");
  await panel.getByLabel("Precio en pesos").fill("45.50");
  await panel.getByLabel("Existencias (opcional)").fill("10");
  await panel.getByRole("button", { name: "Guardar producto" }).click();
  await expect(panel.getByRole("row", { name: /Pan de molde/ })).toContainText("10");
}

test("el comercio escanea y la persona compra con cámara permitida", async ({ page }, testInfo) => {
  const owner = await page.context().newPage();
  const panel = await openMerchantScreen(owner, "escanea");
  const scanButton = panel.getByRole("button", { name: "Escanear", exact: true });
  const scanButtonHidden = expect(scanButton).toBeHidden({ timeout: 2_000 });
  await scanButton.click();
  await expect(panel.locator("#camera-controls")).toBeVisible();
  await scanButtonHidden;
  await expect(panel.getByLabel("Código de barras")).toHaveValue(code, { timeout: 20_000 });
  await expect(panel.getByLabel("Nombre")).toBeFocused();
  await expect(panel.locator("#camera-controls")).toBeHidden();
  await expect(scanButton).toBeVisible();
  await panel.getByLabel("Nombre").fill("Pan de molde");
  await panel.getByLabel("Precio en pesos").fill("45.50");
  await panel.getByLabel("Existencias (opcional)").fill("10");
  await panel.getByRole("button", { name: "Guardar producto" }).click();
  await expect(panel.getByRole("row", { name: /Pan de molde/ })).toContainText("10");

  const customer = await openCustomerScreen(page, "escanea");
  await customer.getByRole("button", { name: "Escanear con la cámara", exact: true }).click();
  await expect(page.getByRole("button", { name: "Permitir", exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Permitir", exact: true }).click();
  await expect(page.getByRole("button", { name: "Permitir", exact: true })).toBeHidden();
  await expect(customer.getByText("Pan de molde")).toBeVisible({ timeout: 20_000 });
  await expect(customer.getByLabel("Código de barras")).not.toBeFocused();
  const cameraButton = customer.getByRole("button", { name: "Escanear con la cámara", exact: true });
  await expect(cameraButton).toBeHidden();
  const video = customer.locator("#camera-view");
  await expect(video).toBeVisible();
  await expect
    .poll(() => video.evaluate((element: HTMLVideoElement) => element.readyState))
    .toBeGreaterThan(2);
  const quantity = customer.locator("#cart li span");
  await expect(quantity).toHaveText("1");
  await page.waitForTimeout(5000);
  await expect(quantity).toHaveText("1");
  await customer.locator("body").screenshot({
    path:
      process.env.ESCANEA_CAMERA_SCREENSHOT ??
      testInfo.outputPath("camara-customer-camera-open.png"),
  });
  await customer.getByRole("button", { name: "Cerrar cámara", exact: true }).click();
  await expect(cameraButton).toBeVisible();
  await expect(customer.getByRole("button", { name: "Seguir con $45.50" })).toBeEnabled();
  await customer.getByRole("button", { name: "Seguir con $45.50" }).click();
  await expect(page.getByText(/Escanea [A-Z2-9]{4} · 1 art\./)).toBeVisible();
  await expect(page.getByText("$45.50", { exact: true })).toBeVisible();
  await pay(page);
});

test("la persona puede escribir el código si no permite la cámara", async ({ page }) => {
  const owner = await page.context().newPage();
  await addProduct(owner);

  const customer = await openCustomerScreen(page, "escanea");
  await customer.getByRole("button", { name: "Escanear con la cámara", exact: true }).click();
  await expect(page.getByRole("button", { name: "No permitir", exact: true })).toBeVisible();
  await page.getByRole("button", { name: "No permitir", exact: true }).click();
  await expect(customer.getByRole("alert")).toHaveText("Sin cámara. Escribe el código.");
  await customer.getByLabel("Código de barras").fill(code);
  await customer.getByRole("button", { name: "Agregar", exact: true }).click();
  await expect(customer.getByText("Pan de molde")).toBeVisible();
});
