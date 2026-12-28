// The products, their codes and the merchant's own things, in a browser: as portal.cjs.
const phone = { width: 390, height: 844 };
const csv = (name, rows) => ({ name, mimeType: 'text/csv', buffer: Buffer.from('\ufeff' + rows.join('\r\n') + '\r\n') });
const choose = async (who, button, f) => { const [c] = await Promise.all([who.page.waitForEvent('filechooser'), who.click(button)]); await c.setFiles(f); };
const must = (ok, what) => { if (!ok) throw new Error(what); };

// a product with only its name and what it is worth
const product = async (who, name) => {
  await who.go('/catalogo/nuevo?tipo=GiftCard'); await who.write('Nombre', name); await who.write('Monto', '2.000'); await who.click('Guardar y salir');
  await who.page.getByRole('heading', { name }).waitFor();
};

require('./people.cjs')(({ trial }) => [
  trial('codes of ones own come in from a sheet', async person => {
    const bruno = await person('bruno@example.com'), n = Date.now().toString(36).toUpperCase();
    await product(bruno, 'Propios ' + n);
    await bruno.follow('Crear lote'); await bruno.choose('Ya tengo mis códigos'); await bruno.choose('Sin vencimiento'); await bruno.click('Revisar la planilla'); await bruno.see('Elegí la planilla con tus códigos'); await bruno.picture('own-codes');
    const good = Array.from({ length: 12000 }, (_, i) => `${i};${n}${String(i).padStart(6, '0')}`);
    await choose(bruno, 'Elegir la planilla', csv('mis-codigos.csv', ['Orden;Código', ...good, '1;AB', '2;' + n + '000001', '3;con espacio']));
    await bruno.see('mis-codigos.csv'); await bruno.click('Revisar la planilla');
    await bruno.see('12.000 códigos listos para cargar'); await bruno.see('3 códigos no se van a cargar'); await bruno.see('Muy corto: 1'); await bruno.see(/Usamos la columna B, «Código»/); await bruno.picture('own-codes-seen');
    await bruno.click('Cargar 12.000 códigos'); await bruno.see(/mis-codigos\.csv: 12\.000 códigos cargados/); await bruno.see('A la venta'); await bruno.picture('own-codes-in');
  }),
  trial('the codes of a lot are downloaded by who knows what that is', async person => {
    const bruno = await person('bruno@example.com');
    await product(bruno, 'Planilla ' + Date.now());
    await bruno.follow('Crear lote'); await bruno.click('Cargar los códigos'); await bruno.see('Elegí dónde se canjean'); await bruno.choose('Se canjean en el portal'); await bruno.write('¿Cuántos códigos?', '30'); await bruno.choose('Sin vencimiento'); await bruno.click('Cargar los códigos');
    await bruno.click('Descargar los códigos'); await bruno.see('Para descargarlos, primero creamos los códigos'); await bruno.click('Crear y descargar'); await bruno.see('Marcalo para seguir'); await bruno.picture('before-codes');
    await bruno.choose('Entiendo que, al descargarlos, soy responsable de dónde los uso');
    const [d] = await Promise.all([bruno.page.waitForEvent('download'), bruno.click('Crear y descargar')]);
    must(/^codigos_planilla-\d+_lote-[\d-]+_[\d-]+\.csv$/.test(d.suggestedFilename()), 'it is ' + d.suggestedFilename());
    // said once in a tab
    const [again] = await Promise.all([bruno.page.waitForEvent('download'), bruno.click('Descargar los códigos')]); must(/csv$/.test(again.suggestedFilename()), 'again');
    await bruno.go('/exportaciones'); await bruno.see('Descargada'); await bruno.picture('sheets');
  }),
  trial('a sheet of what there is, and its states', async person => {
    const ana = await person('ana@example.com'), carla = await person('carla@example.com', phone);
    await ana.go('/exportaciones'); await ana.click('Nueva exportación'); await ana.see(/Hora de Uruguay \(UTC−3\)/); await ana.picture('new-sheet');
    await ana.write('Desde', '2026-12-20'); await ana.write('Hasta', '2026-12-01'); await ana.click('Pedir la planilla'); await ana.see('El desde va antes que el hasta');
    await ana.pick('Planilla', 'Códigos disponibles'); await ana.click('Pedir la planilla');
    const row = ana.page.locator('tbody tr', { has: ana.page.locator('.this') }); await row.getByText('Lista').waitFor();
    const [d] = await Promise.all([ana.page.waitForEvent('download'), row.getByRole('button', { name: 'Descargar' }).click()]); must(/^codigos-disponibles_[\d-]+\.xlsx$/.test(d.suggestedFilename()), 'it is ' + d.suggestedFilename());
    await row.getByText('Descargada').waitFor();
    await carla.go('/exportaciones'); await carla.click('Nueva exportación'); await carla.page.locator('#kind option').first().waitFor({ state: 'attached' }); const kinds = await carla.page.getByLabel('Planilla', { exact: true }).locator('option').allInnerTexts(); must(kinds.join() === 'Canjes', 'at the counter there is ' + kinds); await carla.picture('sheets-phone');
  }),
  trial('the products by their kind, where they are and what they are called', async person => {
    const bruno = await person('bruno@example.com'), name = 'Lista ' + Date.now();
    await product(bruno, name);
    await bruno.see('El alta de este producto quedó a medias'); await bruno.picture('half-made');
    await bruno.follow('Gift cards'); await bruno.page.getByRole('row', { name: new RegExp(name) }).getByText('Alta a medias (Códigos)').waitFor(); await bruno.picture('products');
    await bruno.write('Buscar por nombre', name.toLowerCase()); await bruno.page.keyboard.press('Enter'); await bruno.page.waitForURL(/buscar=lista/);
    await bruno.pick('Estado', 'Alta a medias'); await bruno.page.waitForURL(/estado=HalfMade/); await bruno.page.waitForFunction(() => document.querySelectorAll('tbody tr').length === 1);
    await bruno.follow(name); await bruno.click('Volver'); await bruno.page.waitForURL(/estado=HalfMade/); must(await bruno.page.getByLabel('Buscar por nombre').inputValue() === name.toLowerCase(), 'the list is as it was');
    await bruno.click('Limpiar filtros'); await bruno.page.waitForURL(/gift-cards$/);
    await bruno.follow(name); await bruno.click('Eliminar'); await bruno.click('Eliminar'); await bruno.see('Borrador eliminado');
  }),
  trial('a discount in steps, left in the middle and gone on with', async person => {
    const bruno = await person('bruno@example.com'), name = 'Promo ' + Date.now();
    await bruno.go('/catalogo/nuevo?tipo=Discount'); await bruno.write('Nombre', name); await bruno.write('Porcentaje', '15'); await bruno.picture('new-product');
    // what is written is not lost by a click elsewhere
    await bruno.follow('Publicaciones'); await bruno.see('¿Salir sin guardar?'); await bruno.picture('leaving'); await bruno.click('Quedarme'); must(await bruno.page.getByLabel('Nombre', { exact: true }).inputValue() === name, 'it is there');
    await bruno.click('Guardar y seguir'); await bruno.see('¿Dónde lo usa tu cliente?'); await bruno.picture('first-codes');
    await bruno.choose('Uno para todos'); await bruno.write('El código', 'P' + Date.now().toString(36)); await bruno.write('Tope', '100'); await bruno.choose('Fecha fija'); await bruno.write('Vencen el', '2027-06-30'); await bruno.click('Cargar los códigos');
    await bruno.page.waitForURL(/alta\/publicacion/); await bruno.see('Guardar y seguir'); await bruno.picture('where-offered');
    await bruno.click('Guardar y salir'); await bruno.see('El alta de este producto quedó a medias'); await bruno.follow('Seguir el alta'); await bruno.page.waitForURL(/alta\/(resumen|condiciones)/); await bruno.see('Guardar y salir'); await bruno.picture('go-on');
  }),
  // a merchant of its own, with nothing: the first discount goes to a publication of its own
  trial('a first discount, from nothing to its last step', async person => {
    const nadia = await person('nadia@example.com', phone), name = 'Primero ' + Date.now();
    await nadia.go('/catalogo/nuevo'); await nadia.write('Nombre', name); await nadia.write('Porcentaje', '20'); await nadia.picture('phone-product'); await nadia.click('Guardar y seguir');
    await nadia.see('Para usarlo en tu local, necesitás al menos una sucursal activa'); await nadia.picture('phone-place');
    await nadia.choose('Online'); await nadia.write('Dirección de tu tienda', 'https://nadia.example.com'); await nadia.write('¿Cuántos códigos?', '50'); await nadia.choose('Sin vencimiento'); await nadia.click('Cargar los códigos');
    await nadia.page.waitForURL(/publicacion$/); await nadia.write('Descripción corta', 'Un quinto menos en todo'); must(await nadia.page.getByText('¿Dónde se ofrece?').count() === 0, 'there is nothing to choose'); await nadia.click('Guardar y seguir');
    await nadia.page.waitForURL(/condiciones$/); await nadia.see(/Online, en https:\/\/nadia\.example\.com/); await nadia.click('Guardar y seguir');
    await nadia.page.waitForURL(/imagenes$/); await choose(nadia, 'Subir el logo', __dirname + '/../demo/snack.png'); await nadia.see('Logo guardado');
    await choose(nadia, 'Subir imágenes', __dirname + '/../demo/snack.png'); await nadia.click('Recortar y subir'); await nadia.page.locator('.photos > li > img').waitFor(); await nadia.click('Seguir'); await nadia.see('Marcalo para seguir'); await nadia.picture('phone-images');
    await nadia.choose('Las imágenes no tienen texto, logos ni porcentajes'); await nadia.click('Seguir'); await nadia.page.waitForURL(/resumen$/); await nadia.see('Vista previa en el canal'); await nadia.picture('phone-summary');
    await nadia.click('Enviar a revisión'); await nadia.click('Enviar'); await nadia.see('Listo: estamos revisando tu publicación'); await nadia.see('En revisión'); await nadia.picture('phone-sent');
  }),
]);
