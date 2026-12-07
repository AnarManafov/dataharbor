/**
 * Escapes text for use inside an HTML string, such as an ElMessage shown with
 * dangerouslyUseHTMLString.
 *
 * @param {string} text - The text to escape.
 * @returns {string} - The text with HTML special characters replaced by entities.
 */
export const escapeHtml = (text) => {
  return String(text)
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#39;");
};
