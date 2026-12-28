// What those who run the platform do, in a browser, as portal.cjs does the rest:
// node tries/portal-staff.cjs http://localhost:PORT [DIRECTORY FOR PICTURES]
const phone = { width: 390, height: 800 };
// a merchant of one's own, which nobody else touches: its number and who runs it
const merchant = async (staff, person, name) => {
  const email = `${name.replace(/\W/g, '')}@example.com`.toLowerCase();
  await staff.go('/plataforma/comercios'); await staff.click('Nuevo comercio');
  await staff.write('Nombre del comercio', name); await staff.page.getByText('Gift cards', { exact: true }).click(); await staff.write('Quién lo va a administrar', 'Ema Prueba'); await staff.write('Su email', email);
  await staff.click('Crearlo e invitar'); await staff.page.getByRole('heading', { name }).waitFor();
  const { rows } = await staff.call('mail', { text: email, which: '', page: 0 });
  const link = rows[0].body.match(/http\S+(\/invitacion\S+)/)[1];
  const ema = await person();
  await ema.go(link); await ema.see('Entrás como Administrador.');
  return { ema, email, n: staff.page.url().match(/\d+$/)[0] };
};

require('./people.cjs')(({ trial }) => [
  trial('what waits is seen at once, and goes to where it is done', async person => {
    const staff = await person('equipo@example.com');
    await staff.go('/'); await staff.see('Lo que espera'); await staff.page.locator('.steps, .empty').waitFor(); await staff.picture('staff-start');
    await staff.go('/plataforma/liquidaciones?ver=toPay'); await staff.page.locator('article').first().waitFor(); await staff.picture('staff-payouts');
  }),
  trial('a merchant that the platform makes accepts the terms, and a person approves it', async person => {
    const staff = await person('equipo@example.com'), name = 'Panadería ' + Date.now();
    const { ema, n } = await merchant(staff, person, name);
    await ema.write('Contraseña', 'secreta123'); await ema.click('Entrar'); await ema.wronged(); await ema.picture('staff-invited');
    await ema.page.getByText(/^Acepto los Términos/).click(); await ema.click('Entrar'); await ema.see('Primeros pasos');
    await staff.page.reload(); await staff.click('Pedir cambios'); await staff.click('Pedírselo'); await staff.wronged();
    await staff.write('Qué tiene que cambiar', 'Falta una foto del local'); await staff.click('Pedírselo'); await staff.see('Le pedimos: Falta una foto del local'); await staff.picture('staff-asked');
    await staff.click('Aprobar'); await staff.see(/Al perfil le falta/);
    await staff.click('Dar de baja'); await staff.write('Motivo de la baja', 'Era de prueba'); await staff.click('Dar de baja la cuenta'); await staff.page.locator('.mark', { hasText: 'De baja' }).waitFor();
    await ema.go('/'); await ema.see(`La cuenta de ${name} está de baja`); await ema.picture('staff-closed');
    await staff.go(`/plataforma/comercios/${n}/historial`); await staff.see('Dio de baja la cuenta: Era de prueba'); await staff.see(/Romina Paz/);
  }),
  trial('a name and a value are corrected, and the merchant reads it', async person => {
    const staff = await person('equipo@example.com'), bruno = await person('bruno@example.com'), name = 'Taza ' + Date.now();
    await bruno.go('/catalogo/nuevo?tipo=GiftCard'); await bruno.write('Nombre', name); await bruno.write('Monto', '1.400'); await bruno.click('Crear el producto'); await bruno.page.getByRole('heading', { name }).waitFor();
    await staff.go('/plataforma/comercios'); await staff.write('Nombre, razón social, número fiscal o email', 'aurora'); await staff.click('Buscar'); await staff.page.locator('tbody tr').nth(1).waitFor({ state: 'detached' }); await staff.picture('staff-merchants'); await staff.follow('Café Aurora');
    await staff.see('Datos fiscales'); await staff.picture('staff-file'); await staff.follow('Productos');
    const card = staff.page.locator('article', { hasText: name });
    await card.getByRole('button', { name: 'Corregir el valor' }).click(); await staff.write('Valor correcto', '1.500'); await staff.click('Corregirlo'); await staff.wronged(); await staff.write('Por qué se corrige', 'Faltaban cien'); await staff.picture('staff-correct'); await staff.click('Corregirlo'); await card.getByText('$ 1.500').first().waitFor();
    await card.getByRole('button', { name: 'Cambiar el nombre' }).click(); await staff.write('Nombre nuevo', name + ' grande'); await staff.click('Cambiarlo'); await staff.see(name + ' grande');
    await bruno.go('/historial'); await bruno.see(`Corrigió el valor de ${name}: $ 1.400 → $ 1.500. Faltaban cien`);
  }),
  trial('an account is seen whole before it is verified, and one is loaded for a merchant', async person => {
    const staff = await person('equipo@example.com'), hugo = await person('hugo@example.com');
    await staff.go('/plataforma/comercios?ver=waiting'); await staff.follow('Librería del Puerto');
    await staff.see(/Banco del Sur, ARS, termina en 5201/); await staff.click('Ver los datos'); await staff.see('2850590940090418135201'); await staff.see('No es la razón social'); await staff.see('Ver la constancia'); await staff.picture('staff-bank');
    await staff.click('Rechazarla'); await staff.write('Por qué no sirve', 'El titular tiene que ser la empresa'); await staff.click('Rechazarla'); await staff.see('Rechazada: El titular tiene que ser la empresa');
    await staff.click('Cargarle una cuenta'); await staff.write('Banco', 'Banco del Norte'); await staff.write('CBU o CVU', '2850590940090418135201'); await staff.click('Cargarla ya verificada'); await staff.wronged(); await staff.picture('staff-bank-load');
    await staff.write('CUIT o CUIL del titular', '30-71234567-1'); await staff.click('Cargarla ya verificada'); await staff.see(/Banco del Norte, ARS, termina en 5201/);
    await hugo.go('/banco'); await hugo.see('La cargamos nosotros, con los datos que nos mandaste.');
    await hugo.go('/historial'); await hugo.see('Abrió los datos de la cuenta de Banco del Sur terminada en 5201');
  }),
  trial('who is billed in each country is loaded', async person => {
    const staff = await person('equipo@example.com'), chile = staff.page.locator('article', { hasText: 'Chile' });
    await staff.go('/plataforma/facturacion'); await staff.see('210000000018');
    await chile.getByRole('button').first().click(); await staff.click('Guardarla'); await staff.wronged(); await staff.write('Razón social', 'Regalos Chile SpA'); await staff.write('Número fiscal', '76.123.456-7'); await staff.write('Domicilio', 'Providencia 100, Santiago'); await staff.click('Guardarla'); await chile.getByText('Regalos Chile SpA').waitFor(); await staff.picture('staff-billed');
  }),
  trial('an agreement with decimals, on a phone', async person => {
    const staff = await person('equipo@example.com', phone), { n } = await merchant(staff, person, 'Kiosco ' + Date.now());
    await staff.page.locator('.screen').waitFor(); await staff.picture('staff-file-phone'); await staff.click('Revisarlo y confirmarlo'); await staff.write('Comisión de gift cards (%)', '120'); await staff.click('Confirmar el acuerdo'); await staff.wronged();
    await staff.write('Comisión de gift cards (%)', '12,5'); await staff.click('Confirmar el acuerdo'); await staff.see('12,5 %'); await staff.go(`/plataforma/comercios/${n}/historial`); await staff.see(/gift cards 12,5 %, vouchers 12 %, cada mes y a 30 días/); await staff.picture('staff-past-phone');
  }),
  trial('someone joins the platform, and leaves it', async person => {
    const staff = await person('equipo@example.com'), n = Date.now(), email = `tomas${n}@example.com`;
    await staff.go('/plataforma/equipo'); await staff.click('Sumar a alguien'); await staff.write('Nombre', 'Tomás ' + n); await staff.write('Email', email); await staff.click('Sumarlo'); await staff.see(email);
    const { rows } = await staff.call('mail', { text: email, which: '', page: 0 }), tomas = await person();
    await tomas.go(rows[0].body.match(/http\S+(\/invitacion\S+)/)[1]); await tomas.see(/Vas a llevar la plataforma/); await tomas.write('Contraseña', 'secreta123'); await tomas.click('Entrar'); await tomas.see('Lo que espera');
    await staff.page.reload(); const row = staff.page.locator('tr', { hasText: email }); await row.getByText('Activo').waitFor(); await staff.picture('staff-team'); await row.getByRole('button', { name: 'Sacar' }).click(); await row.getByRole('button', { name: 'Sacarlo del equipo' }).click(); await row.waitFor({ state: 'detached' });
    await tomas.go('/plataforma/comercios'); await tomas.see('Esta página no está');
    await staff.go('/plataforma/correos'); await staff.page.locator('details').first().waitFor(); await staff.picture('staff-mails'); await staff.go('/plataforma/historial'); await staff.page.locator('tbody tr').first().waitFor(); await staff.picture('staff-deeds');
  }),
]);
