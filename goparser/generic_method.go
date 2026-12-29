package goparser

import (
	"errors"
	"slices"
	"strconv"

	"github.com/cogentcore/mvm/lang"
	"github.com/cogentcore/mvm/mtype"
	"github.com/cogentcore/mvm/symbol"
)

// A generic method (Go 1.27) has type parameters of its own:
//
//	func (r *Rand) N[Int intType](n Int) Int
//
// Its symbol has the key of the method and the kind Generic. A call r.N(3)
// instantiates it as a method that is named for its type arguments, N#int, and
// selects that. A generic method does not implement a method of an interface,
// so nothing else needs to know of it.

// recvTypeParams returns the type parameters of the generic type of a receiver,
// params, with the names that the receiver gives them: (l *List[X]) for List[E any].
func (p *Parser) recvTypeParams(recv Tokens, params []typeParam) []typeParam {
	i := recv.Index(lang.BracketBlock)
	if i < 0 {
		return params
	}
	toks, err := p.scanBlock(recv[i].Token, false)
	if err != nil {
		return params
	}
	out := slices.Clone(params)
	for i, name := range toks.Split(lang.Comma) {
		if i < len(out) && len(name) == 1 && name[0].Tok == lang.Ident {
			out[i].name = name[0].Str
		}
	}
	return out
}

// registerGenericMethod registers the template of the generic method that toks
// declare. recv is the receiver type, with a * for a pointer.
func (p *Parser) registerGenericMethod(recv string, toks Tokens) error {
	name := toks[2].Str
	params, err := p.parseTypeParamList(toks[3].Token, false)
	if err != nil {
		return err
	}

	// The signature without the receiver and the type parameters.
	end := toks.LastIndex(lang.BraceBlock)
	if end < 0 {
		end = len(toks)
	}
	sig := append(Tokens{toks[0], toks[2]}, toks[4:end]...)
	restore := p.bindTypeParamPlaceholders(params)
	typ, _, _, err := p.parseFuncSig(sig)
	restore()
	if err != nil {
		return err
	}

	s := p.genericFuncSymbol(name, params, toks, typ)
	tmpl := s.Data.(*genericTemplate)
	tmpl.recv = recv
	if tmpl.pkgPath == "" {
		tmpl.pkgPath = p.CompilingPkg // of a generic receiver that is instantiated
	}
	p.SymSet(p.pkgKey(recv+"."+name), s)
	if p.genericMethods == nil {
		p.genericMethods = map[string]bool{}
	}
	p.genericMethods[name] = true
	return nil
}

// genericMethod returns the generic method with the given name of the operand
// that ends the postfix expression out, or nil if it has none.
func (p *Parser) genericMethod(out Tokens, name string) (*symbol.Symbol, *genericTemplate) {
	if !p.genericMethods[name] {
		return nil, nil
	}
	recv, _ := p.postfixType(out)
	if recv == nil {
		return nil, nil
	}
	if recv.IsPtr() {
		recv = recv.Elem()
	}
	if recv.Name == "" && len(recv.Embedded) == 0 {
		return nil, nil
	}
	s, _ := p.Symbols.MethodByName(&symbol.Symbol{Kind: symbol.Type, Name: "*" + recv.Name, Type: recv}, name, p.Seg)
	if s == nil || s.Kind != symbol.Generic {
		return nil, nil
	}
	tmpl, _ := s.Data.(*genericTemplate)
	if tmpl == nil || tmpl.recv == "" {
		return nil, nil
	}
	return s, tmpl
}

// instantiateGenericMethod makes sure that there is a method of the receiver of
// tmpl for the type arguments, and returns its name.
func (p *Parser) instantiateGenericMethod(tmpl *genericTemplate, typeArgs []*mtype.Type, at Token) (string, error) {
	if len(typeArgs) != len(tmpl.typeParams) {
		return "", p.wrapAt(at, ErrSyntax, "generic %s expects %d type argument(s), got %d", tmpl.name, len(tmpl.typeParams), len(typeArgs))
	}

	// The names of different types can have the same mangled form.
	base := mangledName(tmpl.name, typeArgs)
	name := base
	owner := tmpl.pkgPath + "." + tmpl.recv + "."
	for n := 1; ; n++ {
		prev, ok := p.instArgs[owner+name]
		if !ok {
			break
		}
		if identicalTypeArgs(prev, typeArgs) {
			return name, nil
		}
		name = base + "$" + strconv.Itoa(n)
	}
	if p.instDepth >= maxInstDepth {
		return "", p.wrapAt(at, ErrSyntax, "instantiation cycle: %s", tmpl.name)
	}
	if err := p.checkConstraints(tmpl, typeArgs, at.Pos); err != nil {
		return "", err
	}
	if p.instArgs == nil {
		p.instArgs = map[string][]*mtype.Type{}
	}
	p.instArgs[owner+name] = typeArgs // now, as the body can call the method itself

	// The declaration, with the name of the instance and no type parameters.
	toks := slices.Clone(tmpl.rawTokens)
	toks[2].Str = name
	toks = slices.Delete(toks, 3, 4)
	if err := p.emitGenericMethod(tmpl, toks, typeArgs); err != nil {
		delete(p.instArgs, owner+name)
		key := QualifyName(tmpl.pkgPath, tmpl.recv+"."+name)
		if tmpl.pkgPath == "" || tmpl.recvArgs != nil {
			key = tmpl.recv + "." + name
		}
		delete(p.Symbols, key)
		p.Seg.Del(key)
		return "", err
	}
	return name, nil
}

// emitGenericMethod registers and parses the instance of the generic method tmpl
// that toks declare, and queues its body to be compiled.
func (p *Parser) emitGenericMethod(tmpl *genericTemplate, toks Tokens, typeArgs []*mtype.Type) error {
	scope, compiling, importing := p.scope, p.CompilingPkg, p.importingPkg
	p.scope = ""
	p.instDepth++
	defer func() {
		p.scope, p.CompilingPkg, p.importingPkg = scope, compiling, importing
		p.instDepth--
	}()

	// The unqualified names are of the package of the template, whose path
	// is importingPkg for a declaration, and CompilingPkg for a body.
	p.CompilingPkg, p.importingPkg = "", tmpl.pkgPath
	err := func() error {
		defer p.bindTypeParams(tmpl.recvTypes, tmpl.recvArgs)()
		defer p.bindTypeParams(tmpl.typeParams, typeArgs)()
		_, err := p.registerFunc(toks)
		return err
	}()
	if err != nil {
		return err
	}

	p.CompilingPkg, p.importingPkg = tmpl.pkgPath, ""
	defer p.bindTypeParams(tmpl.recvTypes, tmpl.recvArgs)()
	defer p.bindTypeParams(tmpl.typeParams, typeArgs)()
	fout, err := p.parseFunc(toks)
	if err != nil {
		return err
	}
	if len(fout) == 0 {
		return errors.New("generic method " + tmpl.recv + "." + tmpl.name + " has no body")
	}
	p.instanceDecls = append(p.instanceDecls, DeferredDecl{PkgPath: tmpl.pkgPath, Toks: fout})
	return nil
}
