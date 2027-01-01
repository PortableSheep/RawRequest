const config = require('./config.json');
module.exports = {
  sign: (text) => config.prefix + crypto.sha256(text).slice(0, 12),
};
