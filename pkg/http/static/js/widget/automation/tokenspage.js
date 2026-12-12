// Compatibility shim: the Access Tokens page moved into the user manager
// (widget/user/tokenspage.js). This URL is kept because tests, health scenarios
// and bookmarks probe the old Automation Center module path.
export {TokensPage} from "../user/tokenspage.js";
