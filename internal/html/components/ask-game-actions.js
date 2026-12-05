export function renderAskGameActions(result, filters, {canCreate, openCatalog, showGames, editQuestion}) {
    const intro = document.createElement('p');
    intro.textContent = 'You can use the Site and Official filters to find games. Would you like Ref Ledger to show them?';
    const controls = document.createElement('div');
    controls.className = 'ask-game-actions';
    const feedback = document.createElement('p');
    feedback.setAttribute('role', 'status');
    result.append(intro, controls, feedback);

    const selected = new Map(filters.filter(filter => filter.exact)
        .map(filter => [filter.kind, filter.choices[0].name]));
    const created = new Map();
    let searching = false;

    function button(label, action) {
        const control = document.createElement('button');
        control.type = 'button';
        control.textContent = label;
        control.onclick = action;
        return control;
    }

    function render() {
        controls.replaceChildren();
        if (selected.size === filters.length) {
            const summary = document.createElement('p');
            summary.textContent = filters.map(({kind}) =>
                `${kind === 'site' ? 'Site' : 'Official'} — ${selected.get(kind)}`).join(' · ');
            controls.append(summary, button('Show games', runSearch), button('Edit question', editQuestion));
            return;
        }
        for (const filter of filters) {
            const {kind, name, choices, create} = filter;
            if (selected.has(kind)) continue;
            const group = document.createElement('fieldset');
            const prompt = document.createElement('legend');
            prompt.textContent = choices.length
                ? `Which ${kind} did you mean by “${name}”?`
                : `No matching ${kind} found for “${name}”.`;
            group.append(prompt);
            for (const choice of choices) {
                group.append(button(choice.name, () => {
                    selected.set(kind, choice.name);
                    render();
                }));
            }
            if (canCreate) {
                group.append(button(`Add “${name}” as a ${kind}`, () => {
                    openCatalog(kind, create, values => {
                        if (!result.contains(controls)) return;
                        const savedName = kind === 'site' ? values.name : `${values.firstName} ${values.lastName}`;
                        selected.set(kind, savedName);
                        created.set(kind, savedName);
                        render();
                        if (selected.size === filters.length) runSearch();
                        else feedback.textContent = `Added ${savedName}. Choose the remaining filter to show games.`;
                    });
                }));
            }
            group.append(button('Edit question', editQuestion));
            controls.append(group);
        }
    }

    async function runSearch() {
        if (searching) return;
        searching = true;
        for (const control of controls.querySelectorAll('button')) control.disabled = true;
        try {
            await showGames(Object.fromEntries(selected), [...created.values()]);
        } catch (error) {
            feedback.textContent = error.message || 'Unable to show games. Please try again.';
        } finally {
            searching = false;
            for (const control of controls.querySelectorAll('button')) control.disabled = false;
        }
    }

    render();
}
