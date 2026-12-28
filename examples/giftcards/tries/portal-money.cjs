// What is paid, what is redeemed and what is published, in a browser: as portal.cjs.
const pdf = (name, body) => ({ name, mimeType: 'application/pdf', buffer: Buffer.from(body) });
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
    await staff.write('Referencia de la transferencia', 'TRF-9'); await staff.click('Confirmar el pago'); await of().getByText('Pagada').waitFor();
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
    await ana.pick('Tipo', 'Descuento'); await ana.see('No hay ventas para mostrar.'); await ana.click('Limpiar filtros'); await ana.see('Gift card de $ 1.000'); await ana.picture('sales');
  }),
]);
