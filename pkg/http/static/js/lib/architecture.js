// Used in both dashboards' compiled guest and image forms. Empty means
// the target hypervisor, which may differ from the PolarStar server.
export const architectureOptions = `
    <option value="">{{'host architecture' | i}}</option>
    <option value="x86_64">x86_64</option>
    <option value="aarch64">ARM64 (aarch64)</option>`;

export function architectureLabel(name, arch) {
    return arch ? `${name} · ${arch}` : name;
}
