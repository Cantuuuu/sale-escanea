import { askCamera, startScanner } from "./scanner.js";
import { attempt, call, pesos, ready, toCents } from "./ui/sale.js";

const form = document.querySelector("#product-form");
const productsBody = document.querySelector("#products");
const salesList = document.querySelector("#sales");
const settingsForm = document.querySelector("#settings-form");
const teamDiscountsInput = document.querySelector("#team-discounts");
const testAmount = document.querySelector("#test-amount");
const testPaymentNote = document.querySelector("#test-payment-note");
const retry = document.querySelector("#retry");
const codeInput = document.querySelector("#code");
const saveButton = document.querySelector("#save-product");
const cancelEditButton = document.querySelector("#cancel-edit");
const nameInput = document.querySelector("#name");
const lookupNote = document.querySelector("#lookup-note");
const usePhotoOption = document.querySelector("#use-photo-option");
const usePhotoInput = document.querySelector("#use-photo");
const usePhotoCredit = document.querySelector("#use-photo-credit");
const removePhotoOption = document.querySelector("#remove-photo-option");
const removePhotoInput = document.querySelector("#remove-photo");
const photoSourceNote = document.querySelector("#photo-source");
const cameraButton = document.querySelector("#scan-camera");
const cameraControls = document.querySelector("#camera-controls");
const video = document.querySelector("#camera-view");
const problem = document.querySelector("#problem");
const priceInput = document.querySelector("#price");
const stockInput = document.querySelector("#stock");
const restrictedInput = document.querySelector("#restricted");
const exitForm = document.querySelector("#exit-form");
const exitFolioInput = document.querySelector("#exit-folio");
const exitProblem = document.querySelector("#exit-problem");
const exitResult = document.querySelector("#exit-result");
const exitStatus = document.querySelector("#exit-status");
const exitLines = document.querySelector("#exit-lines");
const markExitButton = document.querySelector("#mark-exit");
const statsShare = document.querySelector("#stats-share");
const statsCustomer = document.querySelector("#stats-customer");
const statsTeam = document.querySelector("#stats-team");
const statsPoints = document.querySelector("#stats-points");
const statsEmptyPoints = document.querySelector("#stats-empty-points");
const statsPayers = document.querySelector("#stats-payers");
const statsProblem = document.querySelector("#stats-problem");
const stats7Button = document.querySelector("#stats-7");
const stats30Button = document.querySelector("#stats-30");
const statsSince = document.querySelector("#stats-since");
let stopCamera = () => {};
let products = [];
let editingProduct = false;
let originalStock;
let installId = "";
let photoAvailable = false;
let lastSuggestedName = "";
let lastLookupCode = "";
let lookupInFlight = "";
let lookupRequest = 0;
let statsDays = 7;
let exitLookupRequest = 0;
let shownExitFolio = "";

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
  photoAvailable = false;
  lastSuggestedName = "";
  lastLookupCode = "";
  lookupInFlight = "";
  lookupRequest += 1;
  lookupNote.hidden = true;
  lookupNote.textContent = "";
  usePhotoOption.hidden = true;
  usePhotoCredit.hidden = true;
  removePhotoOption.hidden = true;
  photoSourceNote.hidden = true;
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
      void suggestProduct();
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
    const nameCell = document.createElement("td");
    const productInfo = document.createElement("div");
    productInfo.className = "product-info";
    if (product.photo_version > 0) {
      const image = document.createElement("img");
      image.className = "product-photo";
      image.alt = "";
      image.src = photoURL(product.code, product.photo_version);
      productInfo.append(image);
    }
    const productDetails = document.createElement("div");
    productDetails.append(element("span", product.name));
    if (product.photo_version > 0 && product.photo_source) {
      productDetails.append(
        element(
          "p",
          `Foto de Open Food Facts, CC BY-SA 3.0 · ${product.photo_source}`,
          "photo-source muted",
        ),
      );
    }
    productInfo.append(productDetails);
    nameCell.append(productInfo);
    row.append(nameCell);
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
      photoAvailable = false;
      usePhotoOption.hidden = true;
      usePhotoCredit.hidden = true;
      removePhotoOption.hidden = product.photo_version <= 0;
      removePhotoInput.checked = false;
      photoSourceNote.hidden = product.photo_version <= 0;
      photoSourceNote.textContent =
        product.photo_version > 0
          ? `Foto de Open Food Facts, CC BY-SA 3.0 · ${product.photo_source}`
          : "";
      lookupNote.hidden = true;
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
    if (sale.exited_at) {
      article.append(element("p", `Salió ${mexicoTime(sale.exited_at)}`));
    }
    salesList.append(article);
  }
}

function mexicoTime(value) {
  return new Intl.DateTimeFormat("es-MX", {
    timeZone: "America/Mexico_City",
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  }).format(new Date(value));
}

function mexicoShortDate(value) {
  return new Intl.DateTimeFormat("es-MX", {
    dateStyle: "short",
    timeZone: "America/Mexico_City",
  }).format(new Date(value));
}

function renderExit(record) {
  shownExitFolio = record.folio;
  exitProblem.hidden = true;
  exitResult.hidden = false;
  exitStatus.classList.remove("problem");
  exitLines.replaceChildren();
  const closedOutside = !record.paid && record.closed_outside_at;
  if (!record.paid && !closedOutside) {
    exitStatus.textContent = "Sin pago confirmado. No lo dejes salir todavía.";
    exitStatus.classList.add("problem");
    exitLines.hidden = true;
    markExitButton.hidden = true;
    return;
  }
  exitLines.hidden = false;
  for (const line of record.lines) {
    exitLines.append(element("li", `${line.qty} × ${line.name}`));
  }
  if (record.exited_at) {
    exitStatus.textContent = `Ya salió a las ${mexicoTime(record.exited_at)}`;
    markExitButton.hidden = true;
    return;
  }
  const screen = record.screen === "team" ? "Caja" : "Cliente";
  exitStatus.textContent = closedOutside
    ? `Cobrado fuera de SALE · ${pesos(record.total_cents)} · ${screen} · ${mexicoTime(record.closed_outside_at)}`
    : `Pagado · ${pesos(record.total_cents)} · ${screen} · ${mexicoTime(record.paid_at)}`;
  markExitButton.hidden = false;
}

function hideExitResult() {
  exitLookupRequest += 1;
  shownExitFolio = "";
  exitResult.hidden = true;
  markExitButton.hidden = true;
}

async function lookupExit() {
  const folio = exitFolioInput.value.trim().toUpperCase();
  exitFolioInput.value = folio;
  hideExitResult();
  const request = exitLookupRequest;
  exitProblem.hidden = true;
  try {
    const record = await call("GET", `panel/exit/${encodeURIComponent(folio)}`);
    if (request !== exitLookupRequest || exitFolioInput.value.trim().toUpperCase() !== folio)
      return;
    renderExit(record);
  } catch (error) {
    if (request !== exitLookupRequest || exitFolioInput.value.trim().toUpperCase() !== folio)
      return;
    exitProblem.textContent = error.message;
    exitProblem.hidden = false;
  }
}

function renderStats(stats) {
  statsShare.textContent = `Autocobro: ${stats.share_percent}% de tus cobros`;
  const since = stats.since ? new Date(stats.since) : null;
  const periodStart = Date.now() - stats.days * 24 * 60 * 60 * 1000;
  const showSince = since && Number.isFinite(since.getTime()) && since.getTime() > periodStart;
  statsSince.hidden = !showSince;
  statsSince.textContent = showSince
    ? `Cuenta desde el ${mexicoShortDate(since)}, cuando empezaste a usar esta versión.`
    : "";
  statsCustomer.textContent = `Cliente: ${stats.escanea.customer.count} · ${pesos(stats.escanea.customer.amount_cents)}`;
  statsTeam.textContent = `Caja: ${stats.escanea.team.count} · ${pesos(stats.escanea.team.amount_cents)}`;
  statsPoints.replaceChildren();
  statsEmptyPoints.hidden = stats.points.length > 0;
  for (const point of stats.points) {
    const row = document.createElement("tr");
    row.append(element("td", point.point_name));
    row.append(element("td", `${point.all_count} · ${pesos(point.all_cents)}`));
    row.append(element("td", `${point.escanea_count} · ${pesos(point.escanea_cents)}`));
    statsPoints.append(row);
  }
  statsPayers.textContent = `Clientes que regresan: ${stats.payers.returning} de ${stats.payers.identified} (${stats.payers.returning_percent}%)`;
}

async function loadStats() {
  statsProblem.hidden = true;
  try {
    const stats = await call("GET", `panel/stats?days=${statsDays}`);
    renderStats(stats);
  } catch (error) {
    statsProblem.textContent = error.message;
    statsProblem.hidden = false;
  }
}

function photoURL(code, version) {
  return `photos/${encodeURIComponent(code)}?install_id=${encodeURIComponent(installId)}&v=${encodeURIComponent(version)}`;
}

function normalizeLookupCode(value) {
  let code = value.replace(/\s/g, "");
  if (!/^\d+$/.test(code) || ![8, 12, 13, 14].includes(code.length)) return "";
  if (code.length === 12) code = `0${code}`;
  if (code.length === 14 && code.startsWith("0")) code = code.slice(1);
  return code;
}

function clearLookup() {
  lookupNote.hidden = true;
  lookupNote.textContent = "";
  usePhotoOption.hidden = true;
  usePhotoCredit.hidden = true;
  photoAvailable = false;
}

function clearSuggestedName() {
  if (lastSuggestedName && nameInput.value === lastSuggestedName) nameInput.value = "";
  lastSuggestedName = "";
}

async function suggestProduct() {
  if (editingProduct) return;
  const code = normalizeLookupCode(codeInput.value);
  if (!code) {
    lookupRequest += 1;
    lastLookupCode = "";
    lookupInFlight = "";
    clearLookup();
    return;
  }
  if (products.some((product) => product.code === code)) {
    lookupRequest += 1;
    lastLookupCode = code;
    lookupInFlight = "";
    clearLookup();
    return;
  }
  if (code === lastLookupCode || code === lookupInFlight) return;

  const request = ++lookupRequest;
  lookupInFlight = code;
  photoAvailable = false;
  lookupNote.hidden = true;
  lookupNote.textContent = "";
  usePhotoOption.hidden = true;
  usePhotoCredit.hidden = true;
  try {
    const suggestion = await call("GET", `panel/lookup/${encodeURIComponent(code)}`);
    if (request !== lookupRequest || normalizeLookupCode(codeInput.value) !== code) return;
    const suggestedName = suggestion.name || "";
    if (!nameInput.value.trim() || nameInput.value === lastSuggestedName) {
      nameInput.value = suggestedName;
      lastSuggestedName = suggestedName;
    } else {
      lastSuggestedName = "";
    }
    lookupNote.textContent = `Sugerencia de Open Food Facts${suggestion.brand ? ` · ${suggestion.brand}` : ""}`;
    lookupNote.hidden = false;
    photoAvailable = suggestion.has_photo === true;
    usePhotoInput.checked = photoAvailable;
    usePhotoOption.hidden = !photoAvailable;
    usePhotoCredit.hidden = !photoAvailable;
    lastLookupCode = code;
  } catch (error) {
    if (request !== lookupRequest || normalizeLookupCode(codeInput.value) !== code) return;
    clearSuggestedName();
    clearLookup();
    lookupNote.textContent = error.message;
    lookupNote.hidden = false;
    lastLookupCode = "";
  } finally {
    if (lookupInFlight === code) lookupInFlight = "";
  }
}

async function refresh() {
  const settings = await call("GET", "panel/settings");
  teamDiscountsInput.value = settings.team_discounts.join(", ");
  const catalog = await call("GET", "panel/products");
  products = catalog.products;
  installId = catalog.install_id;
  renderProducts();
  testAmount.hidden = catalog.test_amount_cents === 0;
  if (!testAmount.hidden) {
    testAmount.textContent = `En una cuenta de prueba se cobra ${pesos(catalog.test_amount_cents)} por pedido, aunque el total sea otro.`;
  }
  testPaymentNote.hidden = catalog.test_amount_cents === 0;
  const result = await call("GET", "panel/sales");
  renderSales(result.sales);
  await loadStats();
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
    if (removePhotoInput.checked) product.photo = "remove";
    else if (photoAvailable && usePhotoInput.checked) product.photo = "openfoodfacts";
    await call("PUT", `panel/products/${encodeURIComponent(codeInput.value.trim())}`, product);
    resetForm();
    await load();
  });
});

codeInput.addEventListener("change", () => void suggestProduct());
codeInput.addEventListener("blur", () => void suggestProduct());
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
exitFolioInput.addEventListener("input", () => {
  hideExitResult();
  exitProblem.hidden = true;
});
exitForm.addEventListener("submit", (event) => {
  event.preventDefault();
  void lookupExit();
});
markExitButton.addEventListener("click", async () => {
  const folio = shownExitFolio;
  if (!folio) return;
  try {
    const record = await call("POST", `panel/exit/${encodeURIComponent(folio)}`);
    renderExit(record);
    const result = await call("GET", "panel/sales");
    renderSales(result.sales);
  } catch (error) {
    if (error.message.includes("Este folio")) {
      await lookupExit();
      return;
    }
    exitProblem.textContent = error.message;
    exitProblem.hidden = false;
  }
});
stats7Button.addEventListener("click", () => {
  statsDays = 7;
  stats7Button.setAttribute("aria-pressed", "true");
  stats30Button.setAttribute("aria-pressed", "false");
  void loadStats();
});
stats30Button.addEventListener("click", () => {
  statsDays = 30;
  stats7Button.setAttribute("aria-pressed", "false");
  stats30Button.setAttribute("aria-pressed", "true");
  void loadStats();
});

retry.addEventListener("click", () => attempt(load));
ready();
void attempt(load);
