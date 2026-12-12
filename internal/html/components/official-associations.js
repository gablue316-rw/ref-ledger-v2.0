(function () {
    "use strict";

    async function load() {
        const response = await fetch("/api/associationsDirectory", {cache: "no-store"});
        if (!response.ok || response.redirected) throw new Error("Unable to load associations.");
        const records = await response.json();
        return (records || []).filter(record => record.objectId && !/^0{24}$/.test(record.objectId))
            .map(record => ({id: record.Id, objectId: record.objectId, name: record.Name}));
    }

    function picker(associations, selected = [], required = "") {
        const element = document.createElement("details");
        const summary = document.createElement("summary");
        const choices = document.createElement("fieldset");
        const legend = document.createElement("legend");
        legend.textContent = "Associations";
        choices.append(legend);
        element.append(summary, choices);

        function checkbox(text) {
            const label = document.createElement("label");
            const input = document.createElement("input");
            input.type = "checkbox";
            input.style.width = "auto";
            input.style.minHeight = "0";
            label.style.display = "flex";
            label.style.gap = "0.5em";
            label.append(input, text);
            choices.append(label);
            return input;
        }

        const none = checkbox("None");
        none.disabled = !!required;
        const options = associations.map(association => {
            const input = checkbox(association.name && association.name !== association.id
                ? association.id + " — " + association.name : association.id);
            input.value = association.objectId;
            input.disabled = association.objectId === required;
            input.checked = input.disabled || selected.includes(input.value);
            return input;
        });
        function values() {
            return options.filter(option => option.checked).map(option => option.value);
        }
        function refresh() {
            const count = values().length;
            none.checked = count === 0;
            summary.textContent = "Associations — " + (count ? count + " selected" : "None");
        }
        choices.addEventListener("change", event => {
            if (event.target === none && none.checked) options.forEach(option => {
                if (!option.disabled) option.checked = false;
            });
            refresh();
        });
        refresh();
        return {element, values};
    }

    window.OfficialAssociations = {load, picker};
})();
