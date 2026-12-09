package main

import (
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/go-faster/errors"
	"github.com/spf13/cobra"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tdp"
	"github.com/gotd/td/tg"
)

const cmdRPC = "rpc"

func (a *app) newRPCCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:     cmdRPC,
		Short:   "Inspect the Telegram RPC schema compiled into this binary",
		GroupID: groupAuth,
	}
	cmd.AddCommand(&cobra.Command{
		Use:   cmdList,
		Short: "List all compiled RPC methods offline",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return a.printer.Emit(rpcNames(slices.Sorted(maps.Keys(rpcRequests()))))
		},
	}, &cobra.Command{
		Use:     "describe <method>",
		Short:   "Show the request fields of a compiled Telegram RPC method",
		Example: "  tg rpc describe messages.getHistory -o json",
		Args:    cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			req, ok := rpcRequests()[args[0]]
			if !ok {
				return errors.Errorf("unknown Telegram RPC method %q", args[0])
			}
			return a.printer.Emit(describeRequest(req))
		},
	})
	return cmd
}

// gotdgen appends Request to the Go type name of TL functions only.
// Compare the complete name: a data constructor can itself end in "Request".
func rpcRequests() map[string]tdp.Object {
	methods := make(map[string]tdp.Object)
	for _, newObject := range tg.TypesConstructorMap() {
		obj := newObject()
		base, ok := strings.CutSuffix(reflect.TypeOf(obj).Elem().Name(), "Request")
		if !ok {
			continue
		}
		req, ok := obj.(tdp.Object)
		if !ok {
			continue
		}
		name := req.TypeInfo().Name
		raw := strings.ReplaceAll(strings.ReplaceAll(name, ".", ""), "_", "")
		if strings.EqualFold(base, raw) {
			methods[name] = req
		}
	}
	return methods
}

type rpcNames []string

func (names rpcNames) MarshalText(w io.Writer) error {
	for _, name := range names {
		if _, err := fmt.Fprintln(w, name); err != nil {
			return err
		}
	}
	return nil
}

type rpcField struct {
	Name     string `json:"name"`
	GoType   string `json:"go_type"`
	Optional bool   `json:"optional"`
}

type rpcDescription struct {
	Name   string     `json:"name"`
	ID     uint32     `json:"id"`
	Layer  int        `json:"layer"`
	Fields []rpcField `json:"fields"`
}

func describeRequest(req tdp.Object) rpcDescription {
	info := req.TypeInfo()
	typ := reflect.TypeOf(req).Elem()
	res := rpcDescription{Name: info.Name, ID: info.ID, Layer: tg.Layer, Fields: make([]rpcField, 0, len(info.Fields))}
	for _, field := range info.Fields {
		member, ok := typ.FieldByName(field.Name)
		if !ok || member.Type == reflect.TypeFor[bin.Fields]() {
			continue
		}
		// On a zero request TypeInfo marks flag-controlled fields as null.
		res.Fields = append(res.Fields, rpcField{Name: field.SchemaName, GoType: member.Type.String(), Optional: field.Null})
	}
	return res
}

func (d rpcDescription) MarshalText(w io.Writer) error {
	if _, err := fmt.Fprintf(w, "%s#%08x (layer %d)\n", d.Name, d.ID, d.Layer); err != nil {
		return err
	}
	for _, f := range d.Fields {
		suffix := ""
		if f.Optional {
			suffix = " (optional)"
		}
		if _, err := fmt.Fprintf(w, "  %s %s%s\n", f.Name, f.GoType, suffix); err != nil {
			return err
		}
	}
	return nil
}
