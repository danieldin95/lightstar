// Role of the signed-in user, read from the <hyper role="..."> shell element
// rendered by the server. The initial value comes from the auth session and is
// refreshed from GET /api/hyper by the navigation widget.
const ADMIN = "admin";
const GUEST = "guest";

export class Role {
    static get() {
        let value = $("hyper").attr("role");
        value = (value || "").toString().trim().toLowerCase();
        return value === ADMIN ? ADMIN : GUEST;
    }

    static isAdmin() {
        return Role.get() === ADMIN;
    }

    static set(role) {
        let value = role === ADMIN ? ADMIN : GUEST;
        $("hyper").attr("role", value);
        return value;
    }
}
