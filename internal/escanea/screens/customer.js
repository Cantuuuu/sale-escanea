import { attempt, call, pesos, propose, ready } from "./ui/sale.js";

const installId = document.body.dataset.installId;
const cartKey = `escanea:cart:${installId}`;
const lastCartKey = `escanea:last-cart:${installId}`;
const list = document.querySelector("#cart");
const form = document.querySelector("#add-form");
const codeInput = document.querySelector("#code");
const total = document.querySelector("#total");
const proposeButton = document.querySelector("#propose");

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
  renderCart();
}

function renderCart() {
  list.replaceChildren();
  let totalCents = 0;
  for (const line of cart) {
    totalCents += line.price_cents * line.qty;
    const item = document.createElement("li");
    item.dataset.code = line.code;
    const details = document.createElement("div");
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
    item.append(details, controls);
    list.append(item);
  }
  total.textContent = pesos(totalCents);
  proposeButton.textContent = `Seguir con ${pesos(totalCents)}`;
  proposeButton.disabled = cart.length === 0;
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

form.addEventListener("submit", (event) => {
  event.preventDefault();
  void attempt(async () => {
    const code = codeInput.value.trim();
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
    } else {
      if (cart.length >= 50) throw new Error("Tu carrito admite hasta 50 productos distintos.");
      cart.push({
        code: product.code,
        name: product.name,
        price_cents: product.price_cents,
        qty: 1,
      });
    }
    saveCart();
    renderCart();
    codeInput.value = "";
    codeInput.focus();
  });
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
  saveCart();
  renderCart();
});

proposeButton.addEventListener("click", () =>
  attempt(() => {
    const cartID = crypto.randomUUID();
    setSessionItem(lastCartKey, cartID);
    return propose("proposals", {
      cart_id: cartID,
      lines: cart.map(({ code, qty }) => ({ code, qty })),
    });
  }),
);

renderCart();
ready();
void clearPaidCart();
