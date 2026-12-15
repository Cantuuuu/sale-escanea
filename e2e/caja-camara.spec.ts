import path from "node:path";
import { fileURLToPath } from "node:url";
import { expect, test } from "@playwright/test";
import { openMerchantScreen, openTeamScreen } from "./sale";

const panCode = "7501000111206";
const videoFixture = path.resolve(
  path.dirname(fileURLToPath(import.meta.url)),
  "fixtures/carrito-qr.y4m",
);

test.use({
  launchOptions: {
    args: [
      "--use-fake-device-for-media-stream",
      "--use-fake-ui-for-media-stream",
      `--use-file-for-fake-video-capture=${videoFixture}`,
    ],
  },
});

test("la caja lee el QR del carrito con la cámara", async ({ page }) => {
  const owner = await page.context().newPage();
  const panel = await openMerchantScreen(owner, "escanea");
  await panel.getByLabel("Código de barras").fill(panCode);
  await panel.getByLabel("Nombre").fill("Pan de molde");
  await panel.getByLabel("Precio en pesos").fill("45.50");
  await panel.getByLabel("Existencias (opcional)").fill("10");
  await panel.getByRole("button", { name: "Guardar producto", exact: true }).click();
  await expect(panel.getByRole("row", { name: /Pan de molde/ })).toContainText("10");

  const cashier = await openTeamScreen(page, "escanea");
  const cameraButton = cashier.getByRole("button", { name: "Escanear", exact: true });
  await cameraButton.click();
  await expect(cashier.locator("#camera-controls")).toBeVisible();
  await expect(cameraButton).toBeHidden();
  await expect(cashier.locator("#cart li")).toContainText("Pan de molde", { timeout: 20_000 });
  await expect(cashier.locator("#cart li span")).toHaveText("2", { timeout: 20_000 });
  await expect(cashier.getByRole("button", { name: "Seguir con $91.00" })).toBeEnabled();
});
