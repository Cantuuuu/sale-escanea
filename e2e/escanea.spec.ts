import { expect, test } from "@playwright/test";
import { expectFits, openCustomerScreen, openMerchantScreen, pay } from "./sale";

const code = "7501000111206";

test("el cliente arma su carrito, paga y el dueño ve la venta", async ({ page }) => {
  const owner = await page.context().newPage();
  const panel = await openMerchantScreen(owner, "escanea");
  await panel.getByLabel("Código de barras").fill(code);
  await panel.getByLabel("Nombre").fill("Pan de molde");
  await panel.getByLabel("Precio en pesos").fill("45.50");
  await panel.getByLabel("Existencias (opcional)").fill("10");
  await panel.getByRole("button", { name: "Guardar producto" }).click();
  const product = panel.getByRole("row", { name: /Pan de molde/ });
  await expect(product).toContainText("10");

  const customer = await openCustomerScreen(page, "escanea");
  await customer.getByLabel("Código de barras").fill(code);
  await customer.getByRole("button", { name: "Agregar", exact: true }).click();
  await customer.getByRole("button", { name: "Agregar una unidad de Pan de molde" }).click();
  await expect(customer.getByRole("button", { name: "Seguir con $91.00" })).toBeEnabled();
  await customer.getByRole("button", { name: "Seguir con $91.00" }).click();

  const concept = page.getByText(/Escanea [A-Z2-9]{4} · 2 art\./);
  await expect(concept).toBeVisible();
  await expect(page.getByText("$91.00", { exact: true })).toBeVisible();
  const folio = (await concept.textContent())?.match(/Escanea ([A-Z2-9]{4})/)?.[1];
  if (!folio) throw new Error("La propuesta no mostró el folio esperado.");
  await pay(page);

  const reopenedCustomer = await openCustomerScreen(page, "escanea");
  await expect(reopenedCustomer.getByRole("button", { name: "Seguir con $0.00" })).toBeDisabled();

  await expect(async () => {
    await owner.reload();
    const ownerPanel = owner.frameLocator("iframe");
    const saleCard = ownerPanel.locator("article", {
      has: ownerPanel.getByText(`Folio ${folio}`),
    });
    await expect(saleCard).toBeVisible();
    await expect(saleCard.getByText("Total: $91.00")).toBeVisible();
    await expect(ownerPanel.getByRole("row", { name: /Pan de molde/ })).toContainText("8");
  }).toPass({ timeout: 15_000 });
});

test("el dueño puede cambiar el precio cuando las existencias quedaron negativas", async ({
  page,
}) => {
  const owner = await page.context().newPage();
  let panel = await openMerchantScreen(owner, "escanea");
  await panel.getByLabel("Código de barras").fill(code);
  await panel.getByLabel("Nombre").fill("Pan de molde");
  await panel.getByLabel("Precio en pesos").fill("45.50");
  await panel.getByLabel("Existencias (opcional)").fill("1");
  await panel.getByRole("button", { name: "Guardar producto", exact: true }).click();
  let product = panel.getByRole("row", { name: /Pan de molde/ });
  await expect(product.locator("td").nth(3)).toHaveText("1");

  const customer = await openCustomerScreen(page, "escanea");
  await customer.getByLabel("Código de barras").fill(code);
  await customer.getByRole("button", { name: "Agregar", exact: true }).click();
  await customer.getByRole("button", { name: "Agregar una unidad de Pan de molde" }).click();
  await customer.getByRole("button", { name: "Seguir con $91.00" }).click();
  await pay(page);

  await expect(async () => {
    await owner.reload();
    panel = owner.frameLocator("iframe");
    product = panel.getByRole("row", { name: /Pan de molde/ });
    await expect(product.locator("td").nth(3)).toHaveText("-1");
  }).toPass({ timeout: 15_000 });
  await product.getByRole("button", { name: "Editar" }).click();
  await panel.getByLabel("Precio en pesos").fill("50.00");
  await panel.getByRole("button", { name: "Guardar cambios", exact: true }).click();

  product = panel.getByRole("row", { name: /Pan de molde/ });
  await expect(product).toContainText("$50.00");
  await expect(product.locator("td").nth(3)).toHaveText("-1");
});

test("el dueño bloquea el código al editar y puede cancelar", async ({ page }) => {
  const owner = await page.context().newPage();
  const panel = await openMerchantScreen(owner, "escanea");
  await panel.getByLabel("Código de barras").fill(code);
  await panel.getByLabel("Nombre").fill("Pan de molde");
  await panel.getByLabel("Precio en pesos").fill("45.50");
  await panel.getByLabel("Existencias (opcional)").fill("10");
  await panel.getByRole("button", { name: "Guardar producto", exact: true }).click();

  const product = panel.getByRole("row", { name: /Pan de molde/ });
  await expect(product.locator("td").nth(3)).toHaveText("10");
  await product.getByRole("button", { name: "Editar" }).click();
  const codeInput = panel.getByLabel("Código de barras");
  await expect(codeInput).toHaveJSProperty("readOnly", true);
  await expect(panel.getByRole("button", { name: "Guardar cambios", exact: true })).toBeVisible();
  await expect(panel.getByRole("button", { name: "Cancelar", exact: true })).toBeVisible();

  await panel.getByLabel("Nombre").fill("Pan cancelado");
  await panel.getByRole("button", { name: "Cancelar", exact: true }).click();
  await expect(codeInput).toHaveJSProperty("readOnly", false);
  await expect(panel.getByRole("button", { name: "Guardar producto", exact: true })).toBeVisible();
  await expect(panel.getByRole("button", { name: "Cancelar", exact: true })).toBeHidden();
  await expect(panel.getByLabel("Nombre")).toHaveValue("");

  await product.getByRole("button", { name: "Editar" }).click();
  await panel.getByLabel("Nombre").fill("Pan actualizado");
  await panel.getByRole("button", { name: "Guardar cambios", exact: true }).click();
  const updatedProduct = panel.getByRole("row", { name: /Pan actualizado/ });
  await expect(updatedProduct).toBeVisible();
  await expect(codeInput).toHaveJSProperty("readOnly", false);
  await expect(panel.getByRole("button", { name: "Guardar producto", exact: true })).toBeVisible();
  await expect(panel.getByRole("button", { name: "Cancelar", exact: true })).toBeHidden();
});

test("el cliente puede agregar productos si el almacenamiento está bloqueado", async ({ page }) => {
  const owner = await page.context().newPage();
  const panel = await openMerchantScreen(owner, "escanea");
  await panel.getByLabel("Código de barras").fill(code);
  await panel.getByLabel("Nombre").fill("Pan de molde");
  await panel.getByLabel("Precio en pesos").fill("45.50");
  await panel.getByRole("button", { name: "Guardar producto", exact: true }).click();

  await page.addInitScript(() => {
    if (location.port === "8782") {
      Storage.prototype.getItem = () => {
        throw new DOMException("blocked", "SecurityError");
      };
      Storage.prototype.setItem = () => {
        throw new DOMException("blocked", "SecurityError");
      };
    }
  });
  const customer = await openCustomerScreen(page, "escanea");
  await customer.getByLabel("Código de barras").fill(code);
  await customer.getByRole("button", { name: "Agregar", exact: true }).click();
  await expect(customer.getByText("Pan de molde", { exact: true })).toBeVisible();
  await expect(customer.getByRole("button", { name: "Seguir con $45.50" })).toBeEnabled();
});

test("las pantallas de cliente y comercio caben en todos los anchos", async ({ page }) => {
  const owner = await page.context().newPage();
  await openMerchantScreen(owner, "escanea");
  await expectFits(owner, "Tu catálogo");
  await openCustomerScreen(page, "escanea");
  await expectFits(page, "Arma tu carrito");
});
