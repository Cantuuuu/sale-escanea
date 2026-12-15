import { askCamera, startScanner } from "./scanner.js";
import { attempt, call, pesos, propose, ready } from "./ui/sale.js";

const installId = document.body.dataset.installId;
const cartKey = `escanea:team-cart:${installId}`;
const form = document.querySelector("#scan-form");
const codeInput = document.querySelector("#code");
const list = document.querySelector("#cart");
const emptyCart = document.querySelector("#empty-cart");
const subtotalOutput = document.querySelector("#subtotal");
const discountOutput = document.querySelector("#discount-total");
const totalOutput = document.querySelector("#total");
const discountButtons = document.querySelector("#discounts");
const proposeButton = document.querySelector("#propose");
const cameraButton = document.querySelector("#scan-camera");
const cameraControls = document.querySelector("#camera-controls");
const video = document.querySelector("#camera-view");
const problem = document.querySelector("#problem");

function getSessionItem(key) {
  try {
    return sessionStorage.getItem(key);
  } catch {
    return null;
  }
}

function setSessionItem(key, value) {
  try {
    sessionStorage.setItem(key, value);
  } catch {}
}

function removeSessionItem(key) {
  try {
    sessionStorage.removeItem(key);
  } catch {}
}

function readCart() {
  try {
    const stored = JSON.parse(getSessionItem(cartKey) ?? "[]");
    if (!Array.isArray(stored)) return [];
    return stored.filter(
      (line) =>
        typeof line?.code === "string" &&
        typeof line?.name === "string" &&
        Number.isSafeInteger(line?.unit_cents) &&
        line.unit_cents > 0 &&
        Number.isInteger(line?.qty) &&
        line.qty >= 1 &&
        line.qty <= 99 &&
        typeof line?.restricted === "boolean",
    );
  } catch {
    return [];
  }
}

let cart = readCart();
let discounts = [];
let discountsLoaded = false;
let selectedDiscount = 0;
let stopCamera = () => {};
let cartRevision = 0;
let pendingReads = 0;
let inputQueue = Promise.resolve();
let restoringCart = cart.length > 0;

function showProblem(message) {
  problem.textContent = message;
  problem.hidden = false;
}

function saveCart() {
  setSessionItem(cartKey, JSON.stringify(cart));
}

function lineButton(label, action, accessibleName, disabled = false) {
  const button = document.createElement("button");
  button.type = "button";
  button.dataset.action = action;
  button.setAttribute("aria-label", accessibleName);
  button.textContent = label;
  button.disabled = disabled;
  return button;
}

function renderDiscounts() {
  discountButtons.replaceChildren();
  for (const percent of [0, ...discounts]) {
    const button = document.createElement("button");
    button.type = "button";
    button.textContent = percent === 0 ? "Sin descuento" : `${percent}%`;
    button.setAttribute("aria-pressed", String(percent === selectedDiscount));
    button.addEventListener("click", () => {
      selectedDiscount = percent;
      renderDiscounts();
      renderCart();
    });
    discountButtons.append(button);
  }
}

function renderCart() {
  list.replaceChildren();
  emptyCart.hidden = cart.length > 0;
  let subtotal = 0;
  for (const line of cart) {
    subtotal += line.unit_cents * line.qty;
    const item = document.createElement("li");
    item.dataset.code = line.code;
    const details = document.createElement("div");
    details.className = "line-details";
    const name = document.createElement("strong");
    name.textContent = line.name;
    details.append(name);
    if (line.restricted) {
      const restricted = document.createElement("p");
      restricted.className = "restricted";
      restricted.textContent = "Solo en caja";
      details.append(restricted);
    }
    const unitPrice = document.createElement("p");
    unitPrice.textContent = `${pesos(line.unit_cents)} cada uno`;
    details.append(unitPrice);
    const controls = document.createElement("div");
    controls.className = "line-controls";
    controls.append(lineButton("−", "minus", `Quitar una unidad de ${line.name}`, line.qty === 1));
    const quantity = document.createElement("span");
    quantity.textContent = String(line.qty);
    controls.append(quantity);
    controls.append(lineButton("+", "plus", `Agregar una unidad de ${line.name}`, line.qty === 99));
    controls.append(lineButton("Quitar", "remove", `Quitar ${line.name}`));
    item.append(details, controls);
    list.append(item);
  }

  const discount = Math.floor((subtotal * selectedDiscount + 50) / 100);
  const total = subtotal - discount;
  subtotalOutput.textContent = pesos(subtotal);
  discountOutput.hidden = selectedDiscount === 0;
  discountOutput.textContent = `Descuento ${selectedDiscount}%: −${pesos(discount)}`;
  totalOutput.textContent = pesos(total);
  proposeButton.textContent = `Seguir con ${pesos(total)}`;
  proposeButton.disabled =
    cart.length === 0 || pendingReads > 0 || restoringCart || !discountsLoaded;
}

async function quote(lines) {
  return call("POST", "team/quote", { install_id: installId, lines });
}

function parseInput(value) {
  const payload = value.trim();
  if (payload.startsWith("ESC1:")) {
    const entries = payload.slice(5).split(",");
    if (entries.length < 1 || entries.length > 50) {
      throw new Error("El QR del carrito no es válido.");
    }
    const lines = entries.map((entry) => {
      const parts = entry.split("*");
      if (parts.length !== 2 || !/^\d+$/.test(parts[0]) || !/^\d+$/.test(parts[1])) {
        throw new Error("El QR del carrito no es válido.");
      }
      const qty = Number(parts[1]);
      if (!Number.isInteger(qty) || qty < 1 || qty > 99) {
        throw new Error("El QR del carrito no es válido.");
      }
      return { code: parts[0], qty };
    });
    return { replace: true, lines };
  }
  if (!/^\d+$/.test(payload)) {
    throw new Error("Escribe un código de barras o escanea el QR del carrito.");
  }
  return { replace: false, lines: [{ code: payload, qty: 1 }] };
}

function showUnknown(unknown) {
  if (unknown.length > 0) {
    showProblem(`No encontramos ${unknown.join(", ")}.`);
  } else {
    problem.hidden = true;
  }
}

async function processInput(value) {
  const input = parseInput(value);
  const result = await quote(input.lines);
  if (input.replace) {
    cartRevision += 1;
    cart = result.lines;
    selectedDiscount = 0;
  } else if (result.lines.length > 0) {
    cartRevision += 1;
    const incoming = result.lines[0];
    const existing = cart.find((line) => line.code === incoming.code);
    if (existing) {
      if (existing.qty + incoming.qty > 99) {
        throw new Error("No puedes llevar más de 99 de cada producto.");
      }
      existing.qty += incoming.qty;
      existing.name = incoming.name;
      existing.unit_cents = incoming.unit_cents;
      existing.restricted = incoming.restricted;
    } else {
      if (cart.length >= 50) throw new Error("La cuenta admite hasta 50 productos distintos.");
      cart.push(incoming);
    }
  }
  showUnknown(result.unknown);
  renderDiscounts();
  saveCart();
  renderCart();
}

function processRead(value, { focusInput = true } = {}) {
  codeInput.value = "";
  pendingReads += 1;
  renderCart();
  inputQueue = inputQueue
    .then(async () => {
      try {
        await processInput(value);
      } catch (error) {
        showProblem(error.message);
      }
    })
    .finally(() => {
      pendingReads -= 1;
      renderCart();
      if (!focusInput) return;
      codeInput.value = "";
      codeInput.focus();
    });
}

function closeCamera() {
  stopCamera();
  stopCamera = () => {};
  cameraControls.hidden = true;
  cameraButton.hidden = false;
}

async function openCamera() {
  closeCamera();
  cameraButton.hidden = true;
  cameraControls.hidden = false;
  const stop = await startScanner(video, {
    formats: ["ean_13", "ean_8", "upc_a", "qr_code"],
    onCode: processRead,
    onProblem: showProblem,
  });
  if (cameraControls.hidden) stop();
  else stopCamera = stop;
}

async function loadDiscounts() {
  try {
    const result = await call("GET", `team/discounts?install_id=${encodeURIComponent(installId)}`);
    discounts = result.team_discounts;
    if (!discounts.includes(selectedDiscount)) selectedDiscount = 0;
  } catch (error) {
    showProblem(error.message);
  } finally {
    discountsLoaded = true;
    renderDiscounts();
    renderCart();
  }
}

async function restoreCart() {
  if (cart.length === 0) return;
  const revision = cartRevision;
  try {
    const result = await quote(cart.map(({ code, qty }) => ({ code, qty })));
    if (revision !== cartRevision) return;
    cartRevision += 1;
    cart = result.lines;
    showUnknown(result.unknown);
    saveCart();
    renderCart();
  } catch (error) {
    showProblem(error.message);
  } finally {
    restoringCart = false;
    renderCart();
  }
}

form.addEventListener("submit", (event) => {
  event.preventDefault();
  processRead(codeInput.value);
});

list.addEventListener("click", (event) => {
  if (!(event.target instanceof Element)) return;
  const button = event.target.closest("button[data-action]");
  if (!button) return;
  const item = button.closest("li");
  const line = cart.find((one) => one.code === item.dataset.code);
  if (!line) return;
  if (button.dataset.action === "plus" && line.qty < 99) line.qty += 1;
  if (button.dataset.action === "minus" && line.qty > 1) line.qty -= 1;
  if (button.dataset.action === "remove") cart = cart.filter((one) => one.code !== line.code);
  cartRevision += 1;
  saveCart();
  renderCart();
});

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
proposeButton.addEventListener("click", () =>
  attempt(async () => {
    closeCamera();
    await inputQueue;
    const previousCart = cart;
    const previousDiscount = selectedDiscount;
    cartRevision += 1;
    const order = {
      cart_id: crypto.randomUUID(),
      lines: cart.map(({ code, qty }) => ({ code, qty })),
      discount_percent: selectedDiscount,
    };
    removeSessionItem(cartKey);
    cart = [];
    selectedDiscount = 0;
    renderDiscounts();
    renderCart();
    try {
      await propose("team/proposals", order);
    } catch (error) {
      cart = previousCart;
      selectedDiscount = previousDiscount;
      cartRevision += 1;
      saveCart();
      renderDiscounts();
      renderCart();
      throw error;
    }
  }),
);

renderDiscounts();
renderCart();
ready();
void loadDiscounts();
void restoreCart();
