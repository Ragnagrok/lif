// The portal in Portuguese and in English, in a browser: as portal.cjs, which is in Spanish.
const must = (ok, what) => { if (!ok) throw new Error(what); };

// what the platform sent to somebody and what it is about, since it leaves in a moment
const mailed = async (staff, email, about) => {
  for (let i = 0; i < 60; i++) {
    const { rows } = await staff.call('mail', { text: email, which: '', page: 0 }), one = rows.find(m => m.subject === about);
    if (one) return one.body;
    await staff.page.waitForTimeout(200);
  }
  throw new Error(`"${about}" did not come to ${email}`);
};

// to change the language loads the page again
const speak = async (who, language, seen) => { await who.page.locator('.languages').selectOption({ label: language }); await who.page.locator('html[lang=' + { 'Español': 'es', 'Português': 'pt', English: 'en' }[language] + ']').waitFor(); await who.see(seen); };

const signUp = async (who, n, email) => {
  await who.go('/entrar'); await speak(who, 'Português', 'Cadastre-se');
  await who.follow('Cadastre-se'); await who.page.getByText(/^Gift cards: /).click();
  await who.write('Nome comercial', 'Livraria ' + n); await who.write('Nome e sobrenome', 'Rita Prova'); await who.write('Seu e-mail', email); await who.write('Seu celular', '099 555 123'); await who.write('Senha', 'secreta123');
  await who.page.getByText('Aceito os Termos e Condições').click();
};

require('./people.cjs')(({ trial }) => [
  trial('one buys in Portuguese, and it is redeemed in Portuguese and in English', async person => {
    const buyer = await person(), ana = await person('ana@example.com');
    await buyer.go('/canal'); await speak(buyer, 'Português', 'Para presentear, ou para você'); await buyer.picture('pt-channel');
    await buyer.write('Buscar', 'Gift card de $ 1.000'); await buyer.page.locator('.covers a').first().click();
    await buyer.page.locator('.offers > li', { hasText: 'Gift card de $ 1.000' }).getByRole('button', { name: 'Comprar' }).click(); await buyer.page.locator('.buying input:focus').waitFor();
    await buyer.write('Seu nome', 'Provas'); await buyer.page.locator('.buying button[type=submit]').click(); await buyer.see(/Pronto, é seu\. O código é/);
    const code = await buyer.page.locator('.buying .code').innerText();
    await ana.go('/'); await speak(ana, 'Português', 'Trouxeram um código?'); await ana.picture('pt-home');
    await ana.write('Trouxeram um código?', code); await ana.click('Validar'); await ana.pick('Você está em', 'Pocitos');
    await ana.see(/Vence em/); await ana.write('Valor a resgatar', '1.250,50'); await ana.click('Resgatar'); await ana.see('É mais que o saldo que resta');
    await ana.write('Valor a resgatar', '250,50'); await ana.click('Resgatar $ 250,50'); await ana.see('Restam $ 749,50.'); await ana.picture('pt-torn');
    await speak(ana, 'English', 'You are at'); await ana.go('/canjear'); await ana.write('Code', code); await ana.click('Check');
    await ana.write('Amount to redeem', '1,000.00'); await ana.click('Redeem'); await ana.see('It is more than the balance that is left');
    await ana.write('Amount to redeem', '49.50'); await ana.click('Redeem $49.50'); await ana.see('$700 is left.'); await ana.picture('en-torn');
    // it is of whoever signs in, wherever they do
    const again = await person('ana@example.com'); await again.go('/canjes'); await again.see('Redemptions'); await again.see(code);
    await buyer.follow('Ver minhas compras'); await buyer.see(code); await buyer.see('Para usar');
  }),
  trial('each reads their mail in the language that they have then', async person => {
    const n = Date.now(), email = `rita${n}@example.com`, rita = await person(), staff = await person('equipo@example.com');
    await signUp(rita, n, email); await rita.picture('pt-signing-up'); await rita.click('Criar conta'); await rita.see('Confirme seu e-mail');
    const body = await mailed(staff, email, 'Confirme seu e-mail'); must(/Dúvidas\? Escreva para/.test(body), body);
    await rita.write('Código', body.match(/\b\d{6}\b/)[0]); await rita.click('Verificar e continuar'); await rita.see('Sua conta está pronta!');
    const { rows } = await staff.call('clients', { text: 'Livraria ' + n, which: '', page: 0 });
    await staff.go('/plataforma/comercios/' + rows[0].id); await staff.see('Livraria ' + n);
    await rita.go('/'); await speak(rita, 'English', 'First steps'); await rita.picture('en-first-steps');
    await staff.click('Pedir cambios'); await staff.write('Qué tiene que cambiar', 'El logo'); await staff.click('Pedírselo');
    const reviewed = await mailed(staff, email, 'We reviewed your account'); must(/This is missing to approve it: El logo/.test(reviewed) && /Questions\? Write to us at/.test(reviewed), reviewed);
  }),
  trial('what a browser asks for is what who comes for the first time reads', async person => {
    const one = await person(null, undefined, 'pt-BR'); await one.go('/canal'); await one.see('Para presentear, ou para você');
    const other = await person(null, { width: 390, height: 844 }, 'en-GB'); await other.go('/entrar'); await other.see('Sign in'); await other.picture('en-signing-in');
    const third = await person(null, undefined, 'de-DE'); await third.go('/canal'); await third.see('Para regalar, o para vos');
  }),
]);
