import { askCamera, startScanner } from "./scanner.js";
import { attempt, call, pesos, ready, toCents } from "./ui/sale.js";

const form = document.querySelector("#product-form");
const productsBody = document.querySelector("#products");
const salesList = document.querySelector("#sales");
const settingsForm = document.querySelector("#settings-form");
const teamDiscountsInput = document.querySelector("#team-discounts");
const testAmount = document.querySelector("#test-amount");
const retry = document.querySelector("#retry");
const codeInput = document.querySelector("#code");
const saveButton = document.querySelector("#save-product");
const cancelEditButton = document.querySelector("#cancel-edit");
const nameInput = document.querySelector("#name");
const cameraButton = document.querySelector("#scan-camera");
const cameraControls = document.querySelector("#camera-controls");
const video = document.querySelector("#camera-view");
const problem = document.querySelector("#problem");
const priceInput = document.querySelector("#price");
const stockInput = document.querySelector("#stock");
const restrictedInput = document.querySelector("#restricted");
let stopCamera = () => {};
let products = [];
let editingProduct = false;
let originalStock;

function element(tag, text, className = "") {
  const node = document.createElement(tag);
  node.textContent = text;
  if (className) node.className = className;
  return node;
}

function resetForm() {
  closeCamera();
  form.reset();
  codeInput.readOnly = false;
  saveButton.textContent = "Guardar producto";
  cancelEditButton.hidden = true;
  editingProduct = false;
  originalStock = undefined;
  cameraButton.hidden = false;
}

function showProblem(message) {
  problem.textContent = message;
  problem.hidden = false;
}

function closeCamera() {
  stopCamera();
  stopCamera = () => {};
  cameraControls.hidden = true;
  cameraButton.hidden = editingProduct;
}

async function openCamera() {
  closeCamera();
  if (editingProduct) return;
  cameraButton.hidden = true;
  cameraControls.hidden = false;
  const stop = await startScanner(video, {
    formats: ["ean_13", "ean_8", "upc_a"],
    onCode(code) {
      codeInput.value = code;
      closeCamera();
      nameInput.focus();
    },
    onProblem: showProblem,
  });
  if (cameraControls.hidden) stop();
  else stopCamera = stop;
}

function renderProducts() {
  productsBody.replaceChildren();
  document.querySelector("#empty-products").hidden = products.length > 0;
  for (const product of products) {
    const row = document.createElement("tr");
    row.append(element("td", product.code));
    row.append(element("td", product.name));
    row.append(element("td", pesos(product.price_cents)));
    const stock = product.stock === null ? "Sin control" : String(product.stock);
    row.append(element("td", stock, product.stock < 0 ? "negative" : ""));
    row.append(element("td", product.restricted ? "Solo en caja" : "Cliente"));
    const actions = document.createElement("td");
    const edit = element("button", "Editar");
    edit.type = "button";
    edit.addEventListener("click", () => {
      closeCamera();
      codeInput.value = product.code;
      nameInput.value = product.name;
      priceInput.value = (product.price_cents / 100).toFixed(2);
      stockInput.value = product.stock === null ? "" : String(product.stock);
      restrictedInput.checked = product.restricted;
      editingProduct = true;
      originalStock = product.stock;
      codeInput.readOnly = true;
      cameraButton.hidden = true;
      saveButton.textContent = "Guardar cambios";
      cancelEditButton.hidden = false;
      nameInput.focus();
    });
    const remove = element("button", "Borrar");
    remove.type = "button";
    remove.addEventListener("click", () =>
      attempt(async () => {
        await call("DELETE", `panel/products/${encodeURIComponent(product.code)}`);
        await load();
      }),
    );
    actions.append(edit, remove);
    row.append(actions);
    productsBody.append(row);
  }
}

function renderSales(sales) {
  salesList.replaceChildren();
  document.querySelector("#empty-sales").hidden = sales.length > 0;
  for (const sale of sales) {
    const article = document.createElement("article");
    article.className = "card";
    article.append(element("h3", `Folio ${sale.folio}`));
    article.append(element("p", sale.screen === "team" ? "Caja" : "Cliente"));
    const lines = document.createElement("ul");
    for (const line of sale.lines) {
      lines.append(element("li", `${line.qty} × ${line.name} · ${pesos(line.unit_cents)}`));
    }
    article.append(lines);
    if (sale.discount_percent > 0) {
      article.append(element("p", `Descuento ${sale.discount_percent}%`));
      article.append(element("p", `Subtotal ${pesos(sale.subtotal_cents)}`));
    }
    article.append(element("p", `Total: ${pesos(sale.total_cents)}`));
    article.append(element("p", `QR: ${sale.point_name || "Sin nombre"}`));
    const paidAt = element("time", new Date(sale.paid_at).toLocaleString("es-MX"));
    paidAt.dateTime = sale.paid_at;
    article.append(paidAt);
    salesList.append(article);
  }
}

async function refresh() {
  const settings = await call("GET", "panel/settings");
  teamDiscountsInput.value = settings.team_discounts.join(", ");
  const catalog = await call("GET", "panel/products");
  products = catalog.products;
  renderProducts();
  testAmount.hidden = catalog.test_amount_cents === 0;
  if (!testAmount.hidden) {
    testAmount.textContent = `En una cuenta de prueba se cobra ${pesos(catalog.test_amount_cents)} por pedido, aunque el total sea otro.`;
  }
  const result = await call("GET", "panel/sales");
  renderSales(result.sales);
}

async function load() {
  retry.hidden = true;
  try {
    await refresh();
  } catch (error) {
    retry.hidden = false;
    throw error;
  }
}

form.addEventListener("submit", (event) => {
  event.preventDefault();
  void attempt(async () => {
    const priceCents = toCents(priceInput.value);
    if (!Number.isSafeInteger(priceCents) || priceCents < 1) {
      throw new Error("Escribe un precio válido en pesos.");
    }
    const stock = stockInput.value === "" ? null : Number(stockInput.value);
    const stockChanged = !editingProduct || stock !== originalStock;
    if (stockChanged && stock !== null && (!Number.isInteger(stock) || stock < 0)) {
      throw new Error("Las existencias deben ser cero o más.");
    }
    const product = {
      name: nameInput.value,
      price_cents: priceCents,
      restricted: restrictedInput.checked,
    };
    if (stockChanged) product.stock = stock;
    await call("PUT", `panel/products/${encodeURIComponent(codeInput.value.trim())}`, product);
    resetForm();
    await load();
  });
});

settingsForm.addEventListener("submit", (event) => {
  event.preventDefault();
  void attempt(async () => {
    const value = teamDiscountsInput.value.trim();
    const discounts = value === "" ? [] : value.split(",").map((part) => Number(part.trim()));
    if (
      discounts.length > 4 ||
      discounts.some((percent) => !Number.isInteger(percent) || percent < 1 || percent > 50) ||
      discounts.some((percent, index) => index > 0 && discounts[index - 1] >= percent)
    ) {
      throw new Error("Usa hasta 4 porcentajes, de 1 a 50, en orden ascendente y sin repetir.");
    }
    await call("PUT", "panel/settings", { team_discounts: discounts });
    await load();
  });
});

cancelEditButton.addEventListener("click", resetForm);
cameraButton.addEventListener("click", async () => {
  problem.hidden = true;
  cameraButton.disabled = true;
  try {
    if (!(await askCamera())) {
      showProblem("Sin cámara. Escribe el código.");
      return;
    }
    await openCamera();
  } catch {
    showProblem("Sin cámara. Escribe el código.");
  } finally {
    cameraButton.disabled = false;
  }
});

document.querySelector("#close-camera").addEventListener("click", closeCamera);

retry.addEventListener("click", () => attempt(load));
ready();
void attempt(load);
