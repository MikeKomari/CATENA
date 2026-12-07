// Entry point bundlers pick for browsers. Importing it fails on purpose:
// a Catena API key in browser code can be read and abused by anyone.
import { BrowserNotSupportedError } from "./client.js";

throw new BrowserNotSupportedError();
