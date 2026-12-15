# Pantallas

Un módulo tiene hasta tres pantallas. Cada una la ve otra persona, se abre en otra app de SALE y trae un pase que sirve para otra cosa. **Haz una pantalla, con sus propias rutas, para cada una que declares en la ficha**, aunque se parezcan.

| Pantalla | La ve | Se abre en | Trae `install_id` | Su pase sirve para |
|---|---|---|---|---|
| [`customer`](#customer-quien-paga) | Quien paga | SALE, al escanear un QR | Sí | Proponer, con `screen: "customer"` |
| [`team`](#team-el-equipo-del-comercio) | El equipo del comercio | SALE Cobros, al cobrar | Sí | Proponer, con `screen: "team"` |
| [`merchant`](#merchant-el-dueño) | El dueño | SALE Negocio, en Módulos | No | Preguntar de quién es (`/sessions`) |

SALE la abre dentro de un marco (`iframe`), en la dirección que dice tu ficha en `screens`:

```
https://ejemplo.mx/propina/?install_id=0198f2a0-…#PASE
```

- El **pase** va después de `#` para que no llegue a los logs. Es una cadena opaca: mándala a tu servidor sin interpretarla, y de ahí a SALE.
- `install_id` en la dirección **no prueba nada**: cualquiera lo puede cambiar. Úsalo para enseñar lo público y deja que SALE revise el pase.
- **Un pase solo sirve en su pantalla.** SALE contesta `wrong_screen` al pase de `customer` o `team` en `/sessions`, al de `merchant` al proponer y, si la propuesta dice `screen`, al de cualquier otra pantalla. Sin `screen`, una propuesta acepta el pase de `customer` o el de `team`: por eso cada ruta propone diciendo la suya. `wrong_screen` es un error de tu módulo, no de la persona, y no se arregla volviendo a abrir la pantalla. Un pase vencido o inventado es `module_session_expired`.
- Tu pantalla no recibe nada más de SALE: ni quién es la persona, ni su celular, ni en qué QR está. El QR llega después, en `point` del evento [`payment.paid`](events.md).
- El marco no da el micrófono ni la ubicación, y la cámara solo si la pides ([abajo](#cámara)). Un lector de códigos de barras USB o Bluetooth sirve siempre: escribe el código como un teclado en un campo de texto.
- Todas se acomodan al ancho que les toque, de 320 a 1440 px. `ui/sale.css` del kit ya lo resuelve en una columna; `expectFits`, en `e2e/sale.ts`, revisa que nada se salga.

## `customer`: quien paga

**Quién y cuándo.** Cualquier persona que escanea el QR de un comercio que eligió tu módulo para ese QR. Si SALE todavía no tiene su celular, se lo pide antes de abrir tu pantalla. Un QR abre un solo módulo.

**Qué llega.** `install_id` en la dirección y el pase de quien paga después de `#`. Dura 15 minutos.

**Qué puede su pase.**
- Proponer en esa instalación y en ese QR: `POST /modules/v1/{module}/proposals` con `"screen": "customer"`. Hasta 30 cada 10 minutos por persona.
- Nada más. No abre `/sessions` ni prueba nada antes de proponer: tu servidor no sabe de quién es hasta que SALE acepta la propuesta.

**Mensajes.** `sale:ready`, `sale:proposal` y `sale:camera` (con `camera.customer`: SALE le pregunta a la persona).

**Qué va aquí.** Lo que la persona elige antes de pagar: un menú, tallas, una propina, un cupón. Lee solo lo público de la instalación (precios, horarios) y calcula el total en tu servidor.

**Nunca.** Pedir celular, correo, tarjeta, contraseñas o datos del banco. Enseñar lo privado del comercio: ventas, pedidos de otros, ajustes. Dar precios libres o descuentos que solo el equipo puede dar. Poner un botón de pagar: SALE enseña el monto y manda el cobro.

**Tamaño.** Un celular: de 320 a unos 400 px de ancho. Girado, el marco ocupa lo que queda bajo el encabezado, hasta unos 600 px de ancho y bajito. Arriba del marco SALE pone "Pides con" y tu marca.

**Después de `sale:proposal`.** SALE enseña el concepto y el total, y la persona manda el cobro a su banco.

**Sin `sale:ready`.** A los 8 segundos SALE avisa "{módulo} no está cargando. Puedes escribir el monto tú." y ofrece escribirlo. Si no hay nada que ofrecer, por ejemplo un catálogo vacío, no lo mandes.

## `team`: el equipo del comercio

**Quién y cuándo.** El dueño o alguien de caja con permiso de cobrar, en SALE Cobros, al cobrar en un QR donde el dueño encendió tu módulo para el equipo. El comercio ya dio sus datos legales.

**Qué llega.** `install_id` en la dirección y el pase del equipo después de `#`. Dura hasta 12 horas, o hasta que esa persona cierra sesión o pierde el permiso de cobrar.

**Qué puede su pase.**
- Proponer en esa instalación y en ese QR: `POST /modules/v1/{module}/proposals` con `"screen": "team"`. Hasta 120 cada 10 minutos por persona.
- Nada más. No abre `/sessions`: **no puede leer nada privado**, como los pedidos o las ventas. Lo privado va en la pantalla `merchant`.
- Lo que solo el equipo puede hacer (un descuento, un precio libre) lo confirma SALE al proponer con `"screen": "team"`: si el pase es de quien paga, contesta `wrong_screen`. Guarda el pedido solo después de que SALE acepte.

**Mensajes.** `sale:ready`, `sale:proposal` y `sale:camera` (con `camera.business`: SALE contesta de inmediato).

**Qué va aquí.** Armar la cuenta rápido: un catálogo con cantidades, un campo para el lector de códigos de barras, lo que el cliente pide de palabra.

**Nunca.** Pedir el celular del cliente: SALE lo pide después, con su permiso. Enseñar lo privado del comercio. Poner un botón de cobrar: SALE enseña el monto y manda el cobro.

**Tamaño.** De un celular (320 a unos 400 px) a una tableta o computadora (hasta unos 1000 px). Arriba del marco SALE pone tu marca y el nombre del QR.

**Después de `sale:proposal`.** SALE enseña el monto, y quien cobra escribe el celular del cliente o le enseña un QR.

**Sin `sale:ready`.** A los 8 segundos SALE avisa "El módulo no está cargando o está vacío." y, si el QR tiene otras formas de cobrar, ofrece "Armar la cuenta de otra forma". No ofrece escribir el monto ahí mismo.

## `merchant`: el dueño

**Quién y cuándo.** Solo el dueño, en SALE Negocio → Módulos → tu módulo, mientras lo tenga encendido. Caja no lo ve.

**Qué llega.** Solo el pase del comercio después de `#`: **no trae `install_id`**. Dura hasta 12 horas, o hasta que el dueño cierra sesión o apaga tu módulo.

**Qué puede su pase.**
- Preguntar de quién es: `POST /modules/v1/{module}/sessions` contesta `install_id` y `test_amount_cents`. Pregúntalo en **cada** solicitud que lea o cambie algo, y usa solo ese `install_id`.
- No propone: con este pase SALE contesta `wrong_screen`.

**Mensajes.** `sale:ready` y `sale:camera` (con `camera.business`: SALE contesta de inmediato). `sale:proposal` no hace nada.

**Qué va aquí.** Ajustes, catálogo y precios, y lo que el módulo sabe de ese comercio: sus pedidos y lo que le llegó en `payment.paid`. Con una cuenta de prueba, `test_amount_cents` dice cuánto se cobra por pedido: díselo al dueño donde ponga precios.

**Nunca.** Datos de otra instalación, ni `payer_ref` ni nada con que se reconozca a quien pagó.

**Tamaño.** Del celular (320 px) a la computadora (hasta unos 1100 px). Arriba del marco SALE pone tu marca y "Módulo de" quien lo hizo.

**Sin `sale:ready`.** A los 8 segundos SALE avisa "El módulo no está cargando. Vuelve a abrirlo en un momento." No hay otra salida: manda `sale:ready` en cuanto cargue, aunque esté vacío, para que el dueño lo llene.

## La marca la pone SALE

SALE escribe el nombre y el ícono de tu módulo arriba del marco ("Pides con…", "Módulo de…") y los repite en el comprobante, en el correo, en las ventas del comercio y en la vista previa del enlace de un QR que te usa. No los pongas otra vez arriba de tu pantalla.
El ícono se ve desde 20 px, con esquinas redondeadas: que llene el cuadro y no lleve texto.

## Mensajes

La pantalla le habla a SALE con `parent.postMessage(mensaje, ORIGEN_DE_SALE)`. Nunca uses `"*"`. Cuáles aplican en cada pantalla, en su tarjeta.

| Mensaje | Cuándo |
|---|---|
| `{ "type": "sale:ready" }` | Ya se puede usar. Sin él, a los 8 segundos SALE avisa que no carga |
| `{ "type": "sale:proposal", "proposalId": "…" }` | Ya hay propuesta. SALE sigue con el cobro |
| `{ "type": "sale:camera" }` | Quieres usar la cámara. SALE te contesta (abajo) |

## Cámara

Se pide en la ficha, con para qué la usas, en infinitivo y sin «tu» ni «su» (hasta 40 caracteres):

```json
"camera": { "business": "leer códigos de barras", "customer": "leer cupones" }
```

`business` es para las pantallas `team` y `merchant`, y `customer` para la de quien paga. SALE lo revisa al aprobar la ficha y cada comercio lo acepta al encender el módulo. Si cambias el motivo, el comercio lo vuelve a aceptar. Mientras no lo acepte, el marco se abre sin cámara.

Antes de abrirla, pídela con `sale:camera` y espera la respuesta. SALE la manda a tu pantalla con su origen: revisa que `event.source` sea `parent` y `event.origin` el de SALE.

```json
{ "type": "sale:camera", "allowed": true }
```

- En `team` y `merchant` contesta de inmediato: `true` si el comercio la aceptó.
- En `customer`, SALE le pregunta a la persona, con tu nombre, tu ícono y tu motivo, y recuerda lo que conteste en ese celular. Si dice que no, o si el comercio no la aceptó, contesta `false`.
- Para darte la cámara, SALE **vuelve a abrir tu pantalla** y te contesta `true` en cuanto mandas `sale:ready`. Guarda antes lo que la persona llevaba, por ejemplo en `sessionStorage`, para no hacerla empezar de nuevo.
- Con `allowed: true`, el navegador todavía puede preguntar o negarla: atrapa el error de `getUserMedia`. Pide solo video.
- Con `false`, ofrece otra salida, como escribir el código a mano.

## Cabeceras obligatorias

| Cabecera | Valor |
|---|---|
| `Content-Security-Policy` | Con `default-src 'self'` y `frame-ancestors` con **solo** el origen de la app que abre esa pantalla |
| `Cache-Control` | `no-store` |
| `Referrer-Policy` | `no-referrer` |

`customer` se abre desde SALE, `team` desde SALE Cobros y `merchant` desde SALE Negocio. Cada app tiene su propio origen.

El marco no deja abrir ventanas ni cambiar de página: solo scripts, formularios y el propio origen.

### Imágenes que no vienen de tu servidor

Con `default-src 'self'` la pantalla solo carga imágenes de tu propio origen: un `<img>` con `blob:` o `data:` no se ve.

Para enseñar la foto que la persona acaba de elegir, antes de subirla, dibújala en un `<canvas>`; no hace falta aflojar la política. Achícala: en iPhone un `<canvas>` de más de 16 millones de píxeles no dibuja, y una foto de un celular reciente pasa de eso.

```js
input.addEventListener("change", async () => {
  const bitmap = await createImageBitmap(input.files[0]).catch(() => null);
  if (!bitmap) return; // No es una imagen que el navegador sepa leer.
  const scale = Math.min(1, 1024 / Math.max(bitmap.width, bitmap.height));
  canvas.width = Math.round(bitmap.width * scale);
  canvas.height = Math.round(bitmap.height * scale);
  canvas.getContext("2d").drawImage(bitmap, 0, 0, canvas.width, canvas.height);
  bitmap.close();
});
```

Ponle `role="img"` y un `aria-label` al `<canvas>`, como el `alt` de una imagen.
