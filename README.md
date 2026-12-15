# Escanea y Llévatelo

[SALE](https://github.com/sale-mx/sale-modulo) cobra con CoDi en México: tu cliente acepta el cobro en la app de su banco, sin tarjeta ni terminal.
**Escanea y Llévatelo** es el autocobro de una tienda dentro de SALE: el cliente escanea sus productos con la cámara de su celular, ve su total y paga sin hacer fila. Si prefiere pasar a caja, le enseña un QR con su carrito.

No es otra app: vive en la pantalla de quien paga, en **SALE Cobros** (la caja) y en **SALE Negocio** (el dueño). Nunca cobra: propone el monto y SALE cobra.

Hasta dónde llega el contrato de SALE, y qué hace el módulo donde no llega: **[FRONTERA.md](FRONTERA.md)**.

## Cómo se usa

<p align="center">
  <img src="docs/capturas/cliente-390.png" width="30%" alt="El cliente arma su carrito: código de barras, cámara, tres productos con su cantidad, total guía de $131.50, Seguir y Pasar a caja.">
  &nbsp;
  <img src="docs/capturas/equipo-390.png" width="30%" alt="La caja arma la cuenta: dos productos, subtotal de $67.50, descuento de caja del 10% y total guía de $60.75.">
  &nbsp;
  <img src="docs/capturas/comercio-390.png" width="30%" alt="El panel del dueño en un celular: salida por folio, resumen de autocobro, alta de productos, descuentos de caja, productos y ventas.">
</p>

### Quien paga

1. Escanea el QR de la tienda y abre **Escanea y Llévatelo**.
2. Escanea los códigos de barras con la cámara o escríbelos. Con **+** y **−** cambia cantidades.
3. Toca **Seguir con $…** y paga con SALE. El folio de cuatro letras va en el concepto del comprobante: es lo que enseña en la puerta.

### La caja, en SALE Cobros

Carga el QR del carrito del cliente, o suma productos con un lector USB o con la cámara. Da los descuentos que solo da el equipo (los que configura el dueño) y cobra lo que es **Solo en caja**, que el cliente no puede agregar desde su celular.

### El dueño, en SALE Negocio

Arma su catálogo escaneando: el módulo sugiere nombre y foto con [Open Food Facts](https://world.openfoodfacts.org). Lleva existencias opcionales, elige los descuentos de caja, ve sus ventas, qué parte de sus cobros pasa por autocobro, cuántos clientes regresan y, en la puerta, si un folio ya pagó.

### En cualquier pantalla

<img src="docs/capturas/comercio-1280.png" width="100%" alt="El panel del dueño en una computadora: salida por folio, resumen de autocobro, alta de productos, descuentos de caja, la tabla de productos con existencias y dos ventas pagadas.">

## Qué guarda

- Catálogo de cada comercio: códigos, nombres, precios, existencias y foto, si el dueño la eligió.
- Los descuentos de caja.
- Cada carrito: productos, subtotal, descuento, total, folio y QR donde se cobró. Si lo cobraste fuera de SALE, la hora en que lo cerraste: descuenta existencias y puede salir por folio, pero no cuenta como pago ni aparece en tus ventas.
- Cada pago del comercio: monto, concepto, QR y hora.
- De quien paga, solo un código anónimo (`payer_ref`) por 90 días, para contar clientes que regresan. Se borra con `payer.forgotten`.

Nunca guarda celular, nombre ni datos de tarjeta. A Open Food Facts solo le manda el código de barras y la dirección de la foto.

## Pruébalo

Necesitas [Docker](https://www.docker.com), [Go 1.27](https://go.dev), [Node 24](https://nodejs.org), [pnpm](https://pnpm.io), `make` y `bash` (en Windows, Git Bash).

1. Clona este repositorio.
2. Instala las pruebas: `cd e2e && pnpm install && cd ..`
3. Corre `make dev` y abre **http://localhost:8780**.

Es SALE completo en tu computadora, con banco y dinero de mentira. En **http://localhost:8781/comercio** entra con `dueno@ejemplo.mx` y `desarrollo`. En el tablero, **http://localhost:8780**, aceptas el cobro como si fueras el banco y ves cada evento que recibe el módulo.

La cámara usa `@zxing/library` 0.21.3 (MIT): Chromium en Linux no ofrece `BarcodeDetector` y la CSP bloquea WebAssembly. El video de prueba con el QR de caja se regenera con `node e2e/fixtures/make-qr.cjs`.

| Dónde               | Qué                                                                                                               |
| ------------------- | ----------------------------------------------------------------------------------------------------------------- |
| `sale.module.json`  | La ficha: nombre, ícono, pantallas y cómo lo buscan los comercios                                                 |
| `internal/escanea/` | Lógica, pantallas y pruebas                                                                                       |
| `migrations/`       | Sus tablas                                                                                                        |
| `e2e/`              | Pruebas de punta a punta contra SALE dev, y las imágenes de este README                                           |
| `infra/`            | Publicación en Google Cloud                                                                                       |
| `kit/`              | El contrato y las piezas de la plantilla. Empieza por [lo que se puede y lo que no](kit/contract/capabilities.md) |

## Comandos

| Comando         | Para qué                                                                      |
| --------------- | ----------------------------------------------------------------------------- |
| `make dev`      | Levanta SALE y el módulo. `Ctrl+C` y otra vez `make run` para ver tus cambios |
| `make check`    | Formato y errores comunes                                                     |
| `make test`     | Pruebas del servidor                                                          |
| `make conforme` | Revisa el contrato, con `make dev` corriendo                                  |
| `make e2e`      | Contrato y pagos completos en un navegador                                    |
| `make audit`    | Vulnerabilidades en dependencias                                              |
| `make capturas` | Vuelve a tomar las imágenes de este README en `docs/capturas`                 |
| `make registro` | Registra el módulo ya publicado con la llave que te dio SALE                  |
| `make publicar` | Publica en Google Cloud con `infra/produccion.env`. La primera vez crea todo  |
| `make secreto`  | Guarda en Google Cloud el secreto que te contestó `make registro`             |
| `make kit`      | Trae la última versión del kit                                                |
| `make stop`     | Apaga SALE y olvida los datos de prueba                                       |

## Siempre al día

Cada día, la acción **actualizar** busca una versión nueva del kit y de SALE. Si las pruebas pasan, la guarda en `main`. Si no pasan, no cambia nada y GitHub avisa.

> [!IMPORTANT]
> Por eso **no se edita `kit/`**: se reemplaza completo.

## Para publicarlo

1. Que pasen `make check`, `make test`, `make e2e` y `make audit`.
2. Prepara dónde publicarlo: el `Dockerfile`, con https y PostgreSQL 18 o más nuevo. Antes de cada versión corre `/server migrate`.
3. La ficha ya trae lo que ve el comercio: [`icon.png`](icon.png), la página del módulo, las palabras con las que lo buscan y el giro (tiendas).
4. Pide una **llave de registro** a [sale@crucerlabs.com](mailto:sale@crucerlabs.com). Sirve para un módulo, una vez, y vence a los 30 días. Con ella te da la dirección de SALE (`SALE_CORE_URL`) y la de sus tres apps (`SALE_ORIGIN`, `SALE_COBROS_ORIGIN`, `SALE_NEGOCIO_ORIGIN`). Dile cuál es tu negocio en SALE: es el que podrá probarlo.
5. Publícalo con las variables de [dev/env.sh](dev/env.sh) y los valores reales, salvo `SALE_MODULE_SECRET`: ahí pon un secreto provisional tuyo (`echo "whsec_$(openssl rand -base64 32)"`), nunca el de `dev/env.sh`, que es público.
6. Corre `make registro DIRECCION=<la de tu módulo>` y pega la llave: te contesta el **secreto** una sola vez.
7. Cambia el provisional por ese secreto en tu servidor. **Nunca lo pongas en el repositorio.**

### En Google Cloud, con un comando

[`infra/publicar.sh`](infra/publicar.sh) hace los pasos 2, 5 y 7: Cloud Run para el servidor, con https; Cloud SQL con PostgreSQL 18 para los datos, y Secret Manager para las contraseñas.

**Sirve para muchos módulos.** Todos comparten una sola base (`modulos`), y cada uno tiene ahí su propia base, usuario y secretos: este módulo usa la base `escanea` y los secretos `escanea-database-url` y `escanea-sale-secret`, y no puede conectarse a la de otro. Cada servidor se duerme cuando nadie lo usa y despierta en uno o dos segundos.

1. Instala [gcloud](https://cloud.google.com/sdk/docs/install) y entra con `gcloud auth login`. Necesitas un proyecto con facturación activa: el mismo para todos tus módulos (el de SALE es `sale-modulos`).
2. Copia `infra/produccion.env.example` como `infra/produccion.env` y pon el ID del proyecto y las cuatro direcciones que te dio SALE. Ese archivo no se sube a Git.
3. `make publicar`. La primera vez crea la base compartida (tarda unos 10 minutos); al final te dice la dirección del módulo.
4. `make registro DIRECCION=<la dirección del módulo>` y pega la llave.
5. `make secreto` y pega el secreto que te contestó. El módulo se reinicia con él.

Para cada versión nueva, solo `make publicar`: migra la base antes de cambiar el servidor.

**Open Food Facts en Cloud Run:** no hace falta configurar nada. El servidor sale a internet por https (la imagen trae certificados) y consulta `world.openfoodfacts.org` por defecto, con límite de tiempo y de tamaño; `OPENFOODFACTS_URL` solo sirve para pruebas. Si Open Food Facts no contesta, el dueño escribe el nombre a mano.

Entra como **No verificado**: solo lo ve tu negocio hasta que SALE revisa el código, los datos que guarda y los servicios que usa. Si después cambias la ficha (nombre, ícono, pantallas o eventos), pide a SALE que la apruebe y no quites rutas mientras tanto: todo está en [Cambiar la ficha](kit/contract/README.md#cambiar-la-ficha).

> [!NOTE]
> Por ahora las llaves son solo por invitación.

## Licencia

[MIT](LICENSE). Hecho a partir de la [plantilla de módulos de SALE](https://github.com/sale-mx/sale-modulo) (MIT). Las imágenes de este README son de las pantallas de este módulo. SALE es de sus dueños; este módulo no está afiliado a SALE.
