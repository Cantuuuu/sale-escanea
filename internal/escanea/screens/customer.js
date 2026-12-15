import { askCamera, onCameraAnswer, startScanner } from "./scanner.js";
import { attempt, call, pesos, propose, ready } from "./ui/sale.js";

const installId = document.body.dataset.installId;
const cartKey = `escanea:cart:${installId}`;
const lastCartKey = `escanea:last-cart:${installId}`;
const cameraPendingKey = "escanea:camera";
const list = document.querySelector("#cart");
const photoCredit = document.querySelector("#photo-credit");
const form = document.querySelector("#add-form");
const codeInput = document.querySelector("#code");
const total = document.querySelector("#total");
const proposeButton = document.querySelector("#propose");
const passButton = document.querySelector("#pass-to-team");
const qrSection = document.querySelector("#cart-qr-section");
const qrHolder = document.querySelector("#cart-qr-holder");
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

let cart = [];
let cameraRequestInFlight = false;
let stopCamera = () => {};
try {
  const stored = JSON.parse(getSessionItem(cartKey) ?? "[]");
  if (Array.isArray(stored)) {
    cart = stored.filter(
      (line) =>
        typeof line?.code === "string" &&
        typeof line?.name === "string" &&
        Number.isSafeInteger(line?.price_cents) &&
        Number.isInteger(line?.qty) &&
        line.qty > 0 &&
        line.qty <= 99,
    );
  }
} catch {
  cart = [];
}

function saveCart() {
  setSessionItem(cartKey, JSON.stringify(cart));
}

async function clearPaidCart() {
  const cartID = getSessionItem(lastCartKey);
  if (!cartID) return;
  try {
    const status = await call(
      "GET",
      `carts/${encodeURIComponent(cartID)}?install_id=${encodeURIComponent(installId)}`,
    );
    if (status.paid !== true) return;
  } catch {
    return;
  }
  cart = [];
  removeSessionItem(cartKey);
  removeSessionItem(lastCartKey);
}

function renderCart() {
  list.replaceChildren();
  let totalCents = 0;
  for (const line of cart) {
    totalCents += line.price_cents * line.qty;
    const item = document.createElement("li");
    item.dataset.code = line.code;
    const info = document.createElement("div");
    info.className = "line-info";
    if (line.photo_version > 0) {
      const image = document.createElement("img");
      image.className = "product-photo";
      image.src = photoURL(line.code, line.photo_version);
      image.alt = "";
      info.append(image);
    }
    const details = document.createElement("div");
    details.className = "line-details";
    const name = document.createElement("strong");
    name.textContent = line.name;
    const price = document.createElement("p");
    price.className = "muted";
    price.textContent = pesos(line.price_cents);
    details.append(name, price);

    const controls = document.createElement("div");
    controls.className = "line-controls";
    controls.append(
      quantityButton("−", "minus", `Quitar una unidad de ${line.name}`, line.qty === 1),
    );
    const quantity = document.createElement("span");
    quantity.textContent = String(line.qty);
    controls.append(quantity);
    controls.append(
      quantityButton("+", "plus", `Agregar una unidad de ${line.name}`, line.qty === 99),
    );
    controls.append(quantityButton("Quitar", "remove", `Quitar ${line.name}`));
    info.append(details);
    item.append(info, controls);
    list.append(item);
  }
  photoCredit.hidden = !cart.some((line) => line.photo_version > 0);
  total.textContent = pesos(totalCents);
  proposeButton.textContent = `Seguir con ${pesos(totalCents)}`;
  proposeButton.disabled = cart.length === 0;
  passButton.disabled = cart.length === 0;
  if (cart.length === 0) qrSection.hidden = true;
  if (!qrSection.hidden) renderCartQR();
}

function photoURL(code, version) {
  return `photos/${encodeURIComponent(code)}?install_id=${encodeURIComponent(installId)}&v=${encodeURIComponent(version)}`;
}

function renderCartQR() {
  const payload = `ESC1:${cart.map(({ code, qty }) => `${code}*${qty}`).join(",")}`;
  const svg = new ZXing.BrowserQRCodeSvgWriter().write(
    payload,
    240,
    240,
    new Map([[ZXing.EncodeHintType.ERROR_CORRECTION, "M"]]),
  );
  svg.id = "cart-qr";
  svg.dataset.payload = payload;
  svg.setAttribute("role", "img");
  svg.setAttribute("aria-label", "QR del carrito para la caja");
  qrHolder.replaceChildren(svg);
}

function quantityButton(label, action, accessibleName, disabled = false) {
  const button = document.createElement("button");
  button.type = "button";
  button.dataset.action = action;
  button.setAttribute("aria-label", accessibleName);
  button.textContent = label;
  button.disabled = disabled;
  return button;
}

async function addCode(value, { focusInput = true } = {}) {
  const code = value.trim();
  if (!code) throw new Error("Escribe el código de barras.");
  const product = await call(
    "GET",
    `products/${encodeURIComponent(code)}?install_id=${encodeURIComponent(installId)}`,
  );
  if (product.restricted) throw new Error(`${product.name} se paga en caja.`);
  const existing = cart.find((line) => line.code === product.code);
  if (existing) {
    if (existing.qty >= 99) throw new Error("No puedes llevar más de 99 de cada producto.");
    existing.qty += 1;
    existing.name = product.name;
    existing.price_cents = product.price_cents;
    existing.photo_version = product.photo_version;
  } else {
    if (cart.length >= 50) throw new Error("Tu carrito admite hasta 50 productos distintos.");
    cart.push({
      code: product.code,
      name: product.name,
      price_cents: product.price_cents,
      qty: 1,
      photo_version: product.photo_version,
    });
  }
  qrSection.hidden = true;
  saveCart();
  renderCart();
  codeInput.value = "";
  if (focusInput) codeInput.focus();
}

function showProblem(message) {
  problem.textContent = message;
  problem.hidden = false;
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
    formats: ["ean_13", "ean_8", "upc_a"],
    onCode(code) {
      codeInput.value = code;
      void attempt(() => addCode(code, { focusInput: false }));
    },
    onProblem: showProblem,
  });
  if (cameraControls.hidden) stop();
  else stopCamera = stop;
}

async function handleCameraAnswer(allowed) {
  if (getSessionItem(cameraPendingKey) !== "pending") return;
  removeSessionItem(cameraPendingKey);
  if (!allowed) {
    showProblem("Sin cámara. Escribe el código.");
    return;
  }
  await openCamera();
}

onCameraAnswer((allowed) => {
  if (!cameraRequestInFlight) void handleCameraAnswer(allowed);
});

form.addEventListener("submit", (event) => {
  event.preventDefault();
  void attempt(() => addCode(codeInput.value));
});

cameraButton.addEventListener("click", async () => {
  problem.hidden = true;
  cameraButton.disabled = true;
  cameraRequestInFlight = true;
  setSessionItem(cameraPendingKey, "pending");
  try {
    const allowed = await askCamera();
    cameraRequestInFlight = false;
    await handleCameraAnswer(allowed);
  } catch {
    cameraRequestInFlight = false;
    removeSessionItem(cameraPendingKey);
    showProblem("Sin cámara. Escribe el código.");
  } finally {
    cameraRequestInFlight = false;
    cameraButton.disabled = false;
  }
});

document.querySelector("#close-camera").addEventListener("click", closeCamera);
passButton.addEventListener("click", () => {
  renderCartQR();
  qrSection.hidden = false;
});
document.querySelector("#hide-cart-qr").addEventListener("click", () => {
  qrSection.hidden = true;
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
  qrSection.hidden = true;
  saveCart();
  renderCart();
});

proposeButton.addEventListener("click", () =>
  attempt(async () => {
    closeCamera();
    const cartID = crypto.randomUUID();
    setSessionItem(lastCartKey, cartID);
    await propose("proposals", {
      cart_id: cartID,
      lines: cart.map(({ code, qty }) => ({ code, qty })),
    });
  }),
);

await clearPaidCart();
renderCart();
ready();
