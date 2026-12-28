// What is paid, what is redeemed and what is published, in a browser: as portal.cjs.
const pdf = (name, body) => ({ name, mimeType: 'application/pdf', buffer: Buffer.from(body) });
const pictures = process.argv[3];
const phone = { width: 390, height: 844 };

require('./people.cjs')(({ trial, buy }) => [
  trial('a payout goes from the invoice to where it arrived', async person => {
    const diego = await person('diego@example.com'), staff = await person('equipo@example.com');
    await diego.go('/liquidaciones'); await diego.see('Tu acuerdo comercial'); await diego.see('Te liquidamos cada mes'); await diego.picture('payouts');
    await diego.pick('Tipo', 'Con factura'); await diego.page.waitForFunction(() => ![...document.querySelectorAll('tbody tr')].some(r => /Orden de pago/.test(r.innerText)));
    await diego.pick('Recepción del pago', 'Sin confirmar'); await diego.see('Ninguna liquidación es así.'); await diego.click('Limpiar filtros');
    await diego.page.locator('tr', { hasText: 'Falta tu factura' }).getByRole('link').click(); await diego.see('A quién facturar'); await diego.see('RUT');
    const choose = async (button, f) => { const [c] = await Promise.all([diego.page.waitForEvent('filechooser'), diego.click(button)]); await c.setFiles(f); };
    await choose('Subir factura', pdf('nota.pdf', 'not a PDF')); await diego.page.locator('.notice.bad').waitFor();
    await choose('Subir factura', pdf('factura.pdf', '%PDF-1.4\n' + Date.now() + '\n%%EOF')); await diego.see('Factura en revisión'); await diego.picture('payout-invoice');
    const name = await diego.page.locator('h1').innerText(), of = () => staff.page.locator('article', { hasText: name });
    await staff.go('/plataforma/liquidaciones'); await of().getByRole('button', { name: 'Aprobar la factura' }).click(); await of().getByRole('button', { name: 'Marcar como pagada' }).click();
    await staff.write('Referencia de la transferencia', 'TRF-9'); await staff.click('Confirmar el pago'); await of().locator('.mark', { hasText: 'Pagada' }).waitFor();
    // the mail comes straight to what there is to say
    await diego.page.goto(diego.page.url() + '?recepcion=avisar'); await diego.write('¿Qué no cuadra?', 'Poco'); await diego.click('Avisar'); await diego.wronged();
    await diego.write('¿Qué no cuadra?', 'Faltan $ 10 en la cuenta'); await diego.click('Avisar'); await diego.see('Estamos revisando lo que nos contaste'); await diego.picture('payout-complaint');
    await diego.click('Confirmar que lo recibí'); await diego.see('No se puede deshacer'); await diego.picture('payout-arrived'); await diego.click('Sí, me llegó'); await diego.see(/La confirmó Diego/);
  }),
  trial('an order of payment is a PDF, on a phone', async person => {
    const diego = await person('diego@example.com', phone);
    await diego.go('/liquidaciones'); await diego.page.locator('tr', { hasText: 'Orden de pago' }).first().waitFor(); await diego.picture('payouts-phone');
    await diego.page.locator('tr', { hasText: 'Pagada' }).filter({ hasText: 'Orden de pago' }).first().getByRole('link').first().click(); await diego.see('Ver comprobante de pago'); await diego.picture('payout-phone');
    const path = await diego.page.getByRole('link', { name: 'Orden de pago (PDF)' }).getAttribute('href');
    const r = await diego.context.request.get(new URL(path, diego.page.url()).href), body = await r.body();
    if (r.headers()['content-type'] !== 'application/pdf' || !body.subarray(0, 5).equals(Buffer.from('%PDF-'))) throw new Error('it is ' + r.status() + ' ' + r.headers()['content-type']);
    const carla = await person('carla@example.com'), no = await carla.context.request.get(new URL(path, diego.page.url()).href);
    if (no.status() !== 404) throw new Error('who may not see it was given it');
  }),
  trial('an account asks for what the banks of its country use', async person => {
    const ana = await person('ana@example.com');
    await ana.go('/perfil'); await ana.follow('Datos bancarios'); await ana.see('Verificada'); await ana.picture('banks');
    await ana.click('Cargar otra cuenta'); await ana.see('la moneda de ese país');
    await ana.pick('País del banco', 'Brasil'); await ana.see('transferencia internacional'); await ana.write('Agencia', '0001'); await ana.write('Clave PIX', 'ana@example.com');
    await ana.pick('País del banco', 'Argentina'); await ana.write('Titular', 'Otra persona'); await ana.see(/El titular no coincide/); await ana.write('Banco', 'Banco del Sur'); await ana.write('CBU o CVU', '2850590940090418135202'); await ana.picture('bank-form');
    await ana.click('Guardar'); await ana.wronged(); await ana.see(/El CBU no es válido/);
    await ana.write('CBU o CVU', '2850590940090418135201'); await ana.write('CUIT o CUIL del titular', '20-12345678-6'); await ana.click('Guardar'); await ana.see('Banco del Sur •••• 5201');
    await ana.click('Retirar'); await ana.see('Retirada');
    await ana.page.setViewportSize(phone); await ana.click('Cambiar cuenta'); await ana.see('País del banco'); await ana.picture('bank-phone');
  }),
  trial('the numbers say what became of what was sold', async person => {
    const ana = await person('ana@example.com');
    await ana.go('/metricas'); await ana.see('Tasa de canje'); await ana.see('Quién te compró'); await ana.see(/Antes, /);
    await ana.pick('Ver en el gráfico', 'Ventas'); await ana.page.getByRole('heading', { name: 'Ventas', level: 3 }).waitFor();
    await ana.pick('Período', 'Últimos 12 meses'); await ana.pick('Agrupar', 'Por día'); await ana.see(/te lo mostramos por semana/); await ana.click('Volver a los últimos 6 meses');
    await ana.go('/ventas'); await ana.pick('Estado', 'Usado en parte'); await ana.page.waitForFunction(() => { const r = [...document.querySelectorAll('tbody tr')]; return r.length && r.every(x => /Usado en parte/.test(x.innerText)); });
    await ana.pick('Tipo', 'Descuento'); await ana.see('No hay ventas para mostrar.'); await ana.click('Limpiar filtros'); await ana.see(/Gift card /); await ana.picture('sales');
  }),
  trial('a publication: photos in their frame, terms that are seen as they are written', async person => {
    const ana = await person('ana@example.com'), demo = __dirname + '/../demo/';
    // one of its own, of a voucher in dollars, that no other has
    const name = 'Cata ' + Date.now();
    await ana.go('/catalogo/nuevo?tipo=Voucher'); await ana.write('Nombre', name); await ana.write('Precio de referencia', '40'); await ana.pick('Moneda', 'USD'); await ana.click('Guardar y salir'); await ana.page.getByRole('heading', { name }).waitFor();
    const id = ana.page.url().split('/').pop(); await ana.go('/publicaciones/nueva?producto=' + id); await ana.page.locator('#products input:checked').waitFor(); await ana.picture('pub-new');
    const there = await ana.page.getByText(/^Ya tenés una publicación de/).count();
    if (!there) { await ana.write('Descripción corta', 'Seis vinos y sus quesos'); await ana.click('Crear publicación'); } else await ana.page.locator('.notice a').first().click();
    await ana.see('Imágenes'); const before = await ana.page.locator('.photos > li').count();
    const [c] = await Promise.all([ana.page.waitForEvent('filechooser'), ana.click('Subir imágenes')]); await c.setFiles([demo + 'snack.png', demo + 'cake.png', demo + 'gift.png', __filename]);
    await ana.see('Encuadrá la imagen 1 de 3'); await ana.see(/quedó afuera/);
    const img = ana.page.locator('.framer .frame img'), left = () => img.evaluate(e => e.style.left + e.style.top), was = await left();
    await ana.page.locator('#zoom').fill('200'); const box = await ana.page.locator('#frame').boundingBox();
    await ana.page.mouse.move(box.x + 300, box.y + 100); await ana.page.mouse.down(); await ana.page.mouse.move(box.x + 200, box.y + 60, { steps: 4 }); await ana.page.mouse.up(); await ana.page.waitForTimeout(200);
    if (await left() === was) throw new Error('it did not move'); const dragged = await left(); await ana.page.locator('#frame').focus(); await ana.page.keyboard.press('ArrowRight'); await ana.page.waitForTimeout(200); if (await left() === dragged) throw new Error('the arrows do not move it');
    await ana.picture('framing'); await ana.click('Recortar y seguir'); await ana.see('Encuadrá la imagen 2 de 3'); await ana.click('Centrar las que faltan');
    await ana.page.waitForFunction(n => document.querySelectorAll('.photos > li > img').length === n && !document.querySelector('.photos .frame'), before + 3);
    // the terms change as they are written, and nothing is sent with something left to save
    await ana.page.getByRole('button', { name: /^Cuándo/ }).click(); await ana.page.getByText('Algunos días y horarios').click(); for (const d of ['Lu', 'Ma', 'Mi']) await ana.page.getByLabel(d, { exact: true }).check();
    await ana.write('Desde las', '09:00'); await ana.write('Hasta las', '18:00'); await ana.page.locator('.client').getByText('Lunes a miércoles, de 09:00 a 18:00.').waitFor();
    await ana.page.getByRole('button', { name: /^Aclaraciones/ }).click(); await ana.page.locator('#notes').fill('Vence en marzo'); await ana.see(/El vencimiento sale de tus lotes/); await ana.page.locator('#notes').fill('Traé tu copa');
    await ana.page.getByRole('button', { name: /^Reglas/ }).click(); await ana.page.locator('#minimum').fill('mucho'); await ana.click('Guardar condiciones'); await ana.see(/No entendemos ese monto/); await ana.page.locator('#minimum').fill('1.500,50'); await ana.page.locator('.client').getByText(/1\.500,50/).waitFor();
    await ana.picture('terms'); await ana.click('Guardar condiciones'); await ana.see('Condiciones guardadas'); await ana.click('Ver las versiones anteriores'); await ana.see(/^Desde el/);
    await ana.page.locator('#long').fill('Con **seis copas** y\n- quesos\n- pan'); await ana.page.locator('.stage strong', { hasText: 'seis copas' }).waitFor(); await ana.click('Computadora'); await ana.picture('preview');
    await ana.click('Guardar la ficha'); await ana.see('Guardado');
    if (pictures) await ana.page.screenshot({ path: pictures + '/publication-whole.png', fullPage: true });
  }),
  // with a name that no other trial buys with, since they go at once and it looks at the last two
  trial('a purchase of several things, and each with its code', async person => {
    const buyer = await person(null, phone);
    await buyer.find('Gift card de $ 1.000'); const li = t => buyer.page.locator('.offers > li', { hasText: t });
    await li('Gift card de $ 1.000').getByRole('button').first().click(); await buyer.write('Cuántos', '2'); await buyer.see('Comprar por $ 2.000'); await buyer.click('Sumar a tu compra'); await buyer.see('Quedó en tu compra');
    await li('Gift card a elección').getByRole('button').first().click(); await buyer.write('De cuánto', '20.000'); await buyer.click('Sumar a tu compra'); await buyer.wronged(); await buyer.write('De cuánto', '1.500'); await buyer.click('Sumar a tu compra');
    await buyer.follow('Tu compra (3)'); await buyer.page.reload(); await buyer.see('Comprar por $ 3.500'); await buyer.picture('basket');
    await buyer.page.getByRole('button', { name: 'Uno menos de Gift card de $ 1.000' }).click(); await buyer.write('Tu nombre', 'Varias'); await buyer.click('Comprar por $ 2.500'); await buyer.see(/Son 2 códigos/);
    await buyer.follow('Ver mis compras'); await buyer.page.locator('.ticket').nth(1).waitFor(); if (!/1\.500/.test(await buyer.page.locator('.ticket').first().innerText() + await buyer.page.locator('.ticket').nth(1).innerText())) throw new Error('it is not there'); await buyer.page.locator('.ticket summary').first().click(); await buyer.see('Vigencia'); await buyer.picture('bought');
  }),
  trial('who attends begins at the counter, and sees their day', async person => {
    const buyer = await person(), fabian = await person('fabian@example.com'), code = await buy(buyer, 'Gift card de $ 1.000');
    await fabian.go('/'); await fabian.see('Hola, Fabián'); await fabian.see('Hoy en tus sucursales'); await fabian.see('¿Un código no pasa?');
    await fabian.write('Código', code); await fabian.click('Validar'); await fabian.see('Elegí en qué sucursal estás para poder canjear.');
    await fabian.pick('Estás en', 'Pocitos'); await fabian.see('Hoy en Pocitos'); await fabian.click('Validar');
    await fabian.page.waitForFunction(() => document.querySelector('#amount')?.value === '1.000'); await fabian.write('Monto a canjear', '400'); await fabian.see('Se cobran $ 400. Le quedan $ 600 para otra compra.'); await fabian.picture('counter');
    await fabian.click('Canjear $ 400'); await fabian.see('Se usaron $ 400. Le quedan $ 600.'); await fabian.page.locator('.today tr', { hasText: 'Gift card' }).first().waitFor(); await fabian.picture('counter-done');
    // from any page the key / comes here, and the branch is still the one that was chosen
    await fabian.follow('Ver todos'); await fabian.page.locator('tr', { hasText: code }).waitFor(); if (await fabian.page.getByLabel('Sucursal', { exact: true }).inputValue() === '') throw new Error('the branch is not filtered');
    await fabian.pick('Medio', 'Tu sistema, por la API'); await fabian.see('No hay canjes con esos filtros.'); await fabian.click('Limpiar filtros');
    // in Centro there are a hundred more by now, of the trial that goes beside this one
    await fabian.pick('Sucursal', 'Pocitos'); await fabian.page.locator('tr', { hasText: code }).waitFor(); await fabian.picture('redeemed');
    await fabian.page.locator('h1').click(); await fabian.page.keyboard.press('/'); await fabian.page.locator('#code:focus').waitFor(); await fabian.see('Historial reciente');
    if (await fabian.page.getByLabel('Estás en').evaluate(s => s.selectedOptions[0].text) !== 'Pocitos') throw new Error('the branch was forgotten');
    await fabian.page.keyboard.type('a/b'); if (await fabian.page.locator('#code').inputValue() !== 'a/b') throw new Error('one cannot write a /');
    await fabian.write('Código', 'nada'); await fabian.click('Validar'); await fabian.see('No encontramos ese código. Revisá que esté bien escrito.'); await fabian.picture('counter-no');
    await fabian.page.route('**/calls/tryCode', r => r.abort()); await fabian.click('Validar'); await fabian.see('No pudimos validar el código. Verificá que sea correcto.'); await fabian.see('No hay conexión con el servidor.');
    await fabian.follow('Qué significa y qué hacer'); await fabian.see('ayuda@example.com'); await fabian.picture('help');
  }),
  trial('many: a sheet, what will happen to each, and a cut in the middle', async person => {
    const buyer = await person(), bruno = await person('bruno@example.com');
    await buy(buyer, 'El segundo café'); const list = await buyer.call('benefits'), all = list.flatMap(b => b.offers), card = all.find(o => o.name === 'Gift card a elección');
    const sold = []; for (let i = 0; i < 6; i++) sold.push(...(await buyer.call('buy', { lines: [{ product: card.id, amount: '500.0000', units: 20 }], reference: 'many-' + Date.now() + i, person: null }).then(r => { if (r.type !== 'Right') throw new Error(JSON.stringify(r)); return r; })).value.map(x => x.code));
    if (sold.length !== 120) throw new Error('bought ' + sold.length);
    const lines = ['código', ...sold, 'NOEXISTE1234', sold[0], 'x'.repeat(70)];
    await bruno.go('/canjear/varios'); await bruno.pick('Se canjean en', 'Centro');
    const [c] = await Promise.all([bruno.page.waitForEvent('filechooser'), bruno.click('Subir una planilla')]); await c.setFiles({ name: 'caja.csv', mimeType: 'text/csv', buffer: Buffer.from(lines.join('\n')) });
    await bruno.see('123 códigos'); await bruno.see(/tiene más de 64 caracteres/); await bruno.picture('many-list'); await bruno.click('Revisar los códigos');
    await bruno.see('Se canjean: 120'); await bruno.see('Total: $ 60.000'); await bruno.see('No existen: 2'); await bruno.see('Repetidos en la lista: 1'); await bruno.picture('many-preview');
    await bruno.click('Cambiar la lista'); if (!(await bruno.page.getByLabel('Códigos', { exact: true }).inputValue()).includes(sold[5])) throw new Error('the list was lost'); await bruno.click('Revisar los códigos');
    // the first hundred get there; the rest get there too, but nobody hears of it
    let calls = 0; await bruno.page.route('**/calls/confirmMany', async route => { if (++calls === 1) return route.continue(); if (calls === 2) await route.fetch(); await route.abort(); });
    await bruno.click('Canjear 120 códigos'); await bruno.see('Se cortó la conexión. Probando de nuevo…'); await bruno.page.getByRole('button', { name: 'Reintentar 20 pendientes' }).waitFor({ timeout: 25000 }); await bruno.see('Pendientes: 20'); await bruno.picture('many-cut');
    // who leaves is asked first, and who comes back finds it
    await bruno.follow('Canjes'); await bruno.see('¿Salir con la tanda a medias?'); await bruno.page.keyboard.press('Escape'); await bruno.see('Pendientes: 20');
    await bruno.follow('Canjes'); await bruno.see('¿Salir con la tanda a medias?'); await bruno.picture('many-leaving'); await bruno.click('Salir igual'); await bruno.see('Usos informados');
    await bruno.page.goBack(); await bruno.page.getByRole('button', { name: 'Reintentar 20 pendientes' }).waitFor(); await bruno.page.unroute('**/calls/confirmMany');
    await bruno.click('Reintentar 20 pendientes'); await bruno.see('Terminó: así quedó cada código.'); await bruno.see('Se canjearon: 120'); await bruno.picture('many-done');
    const [d] = await Promise.all([bruno.page.waitForEvent('download'), bruno.follow('Descargar el resultado')]), sheet = require('fs').readFileSync(await d.path(), 'utf8').trim().split('\n');
    if (sheet.length !== 124 || !/;Canjeado;.*;500;UYU;RDM-\d+/.test(sheet[1])) throw new Error('the sheet is ' + sheet.length + ' ' + sheet[1]);
    const [tab] = await Promise.all([bruno.context.waitForEvent('page'), bruno.page.locator('tbody a').first().click()]); await tab.getByText('Lo canjeó').waitFor();
    await bruno.page.setViewportSize(phone); await bruno.picture('many-phone'); await bruno.click('Canjear otros'); await bruno.page.getByLabel('Códigos', { exact: true }).waitFor();
  }),
]);
