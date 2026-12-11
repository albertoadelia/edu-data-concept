// Package version guards the program version in one place.
//
// A port Go começa uma numeração própria (1.0.0): é um programa novo, com uma
// linguagem e um binário diferentes, e não deve herdar o número da versão
// Electron (1.35.0), para não confundir instalações e actualizações.
package version

// Number é a versão mostrada na janela, no ecrã de entrada e nos diagnósticos.
const Number = "1.0.0"

// App é o nome comercial do programa.
const App = "EduData Concept"
