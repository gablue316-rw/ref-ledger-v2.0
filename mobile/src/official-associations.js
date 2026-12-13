export function eligibleOfficial(official, association, associations) {
    if (!association || !official?.associationIds?.length) return true;
    const objectId = associations.find(item => item.id === association)?.objectId;
    return official.associationIds.includes(objectId);
}

export function officialAssociationPicker(associations, selected = [], required = "") {
    const catalog = new Map(associations.filter(item => item.objectId).map(item => [item.objectId, item]));
    const assigned = new Set([...selected, ...(required ? [required] : [])]);
    const element = document.createElement("fieldset");
    element.className = "official-association-picker";
    const legend = document.createElement("legend");
    legend.textContent = "Associations";
    const chips = document.createElement("div");
    chips.className = "official-association-chips";
    chips.setAttribute("aria-live", "polite");
    const controls = document.createElement("div");
    controls.className = "official-association-add";
    const label = document.createElement("label");
    label.textContent = "Add an association";
    const select = document.createElement("select");
    label.append(select);
    const add = document.createElement("button");
    add.type = "button";
    add.textContent = "Add";
    controls.append(label, add);
    element.append(legend, chips, controls);

    function render() {
        chips.replaceChildren();
        for (const id of assigned) {
            const association = catalog.get(id);
            const code = association?.id || "Unavailable association";
            const chip = document.createElement("span");
            chip.className = "official-association-chip";
            chip.title = association?.name || code;
            chip.textContent = code;
            if (id === required) {
                const note = document.createElement("small");
                note.textContent = "Required";
                chip.append(note);
            } else {
                const remove = document.createElement("button");
                remove.type = "button";
                remove.textContent = "×";
                remove.setAttribute("aria-label", "Remove " + code);
                remove.onclick = () => {
                    assigned.delete(id);
                    render();
                    select.focus();
                };
                chip.append(remove);
            }
            chips.append(chip);
        }
        if (!assigned.size) {
            const empty = document.createElement("span");
            empty.className = "official-association-empty";
            empty.textContent = "No associations assigned";
            chips.append(empty);
        }
        const available = [...catalog.values()].filter(item => !assigned.has(item.objectId));
        select.replaceChildren(new Option(available.length ? "Choose an association" : "No additional associations", ""));
        for (const item of available) {
            const text = item.name && item.name !== item.id ? item.id + " — " + item.name : item.id;
            select.add(new Option(text, item.objectId));
        }
        select.disabled = !available.length;
        add.disabled = true;
    }

    select.onchange = () => { add.disabled = !select.value; };
    add.onclick = () => {
        if (!select.value) return;
        assigned.add(select.value);
        render();
        if (select.disabled) {
            element.tabIndex = -1;
            element.focus();
        } else {
            select.focus();
        }
    };
    render();
    return {
        element,
        values: () => [...assigned],
        setDisabled(disabled) {
            element.disabled = disabled;
            select.disabled = select.options.length === 1;
            add.disabled = !select.value;
        }
    };
}
