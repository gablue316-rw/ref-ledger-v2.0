(function () {
    "use strict";

    async function load() {
        const response = await fetch("/api/associationsDirectory", {cache: "no-store"});
        if (!response.ok || response.redirected) throw new Error("Unable to load associations.");
        const records = await response.json();
        return (records || []).filter(record => record.objectId && !/^0{24}$/.test(record.objectId))
            .map(record => ({id: record.Id, objectId: record.objectId, name: record.Name}));
    }

    const style = document.createElement("style");
    style.textContent = `
.official-association-picker {
    grid-column: 1 / -1;
    min-width: 0;
    margin: 12px 0;
    padding: 10px 0 0;
    border: 0;
    border-top: 1px solid #dce5ef;
}
.official-association-picker legend {
    padding: 0 8px 0 0;
    font-size: 1rem;
    font-weight: 700;
}
.official-association-chips {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    min-height: 36px;
    margin-bottom: 12px;
}
.official-association-chip {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    padding: 4px 9px 4px 11px;
    border: 1px solid #c7dbf7;
    border-radius: 24px;
    background: #e8f1ff;
    color: #143e73;
    font-weight: 650;
}
.official-association-chip small, .official-association-empty {
    color: #52657d;
}
.official-association-picker .official-association-chip button {
    min-width: 32px;
    min-height: 32px;
    padding: 0;
    border: 0;
    border-radius: 50%;
    background: transparent;
    color: #143e73;
    font: inherit;
    font-size: 20px;
    line-height: 1;
    cursor: pointer;
}
.official-association-picker .official-association-chip button:hover {
    background: #d3e3f8;
}
.official-association-add {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    align-items: end;
    gap: 8px;
}
.official-association-picker .official-association-add label {
    display: grid;
    gap: 5px;
    min-width: 0;
    margin: 0;
    font-weight: 600;
}
.official-association-picker .official-association-add :is(select, button) {
    min-height: 43px;
    margin: 0;
    padding: 8px 11px;
    border: 1px solid #bdcada;
    border-radius: 8px;
    background: white;
    color: #173b64;
    font: inherit;
}
.official-association-picker .official-association-add select {
    width: 100%;
    min-width: 0;
    text-overflow: ellipsis;
}
.official-association-picker .official-association-add button:disabled {
    opacity: .55;
    cursor: default;
}
.official-association-picker :is(button, select):focus-visible {
    outline: 3px solid #6b9adb;
    outline-offset: 2px;
}
`;
    document.head.append(style);

    function officialAssociationPicker(associations, selected = [], required = "") {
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

    window.OfficialAssociations = {load, picker: officialAssociationPicker};
})();
