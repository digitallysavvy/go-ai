package jsonstr_test

import (
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

type in1F struct {
	A  int    `json:"a"`
	Fn func() `json:"fn"`
}

type in1N struct {
	A  int    `json:"a"`
	Fn func() `json:"-"`
}

type W1F struct {
	B int `json:"b"`
	in1F
}
type W1N struct {
	B int `json:"b"`
	in1N
}

type in2F struct {
	A  int    `json:"a"`
	Fn func() `json:"fn"`
}

type in2N struct {
	A  int    `json:"a"`
	Fn func() `json:"-"`
}

type W2F struct {
	B int `json:"b"`
	in2F
}
type W2N struct {
	B int `json:"b"`
	in2N
}

type in3F struct {
	A  int    `json:"a"`
	Fn func() `json:"fn"`
}

type in3N struct {
	A  int    `json:"a"`
	Fn func() `json:"-"`
}

type W3F struct {
	B    int `json:"b"`
	in3F `json:"emb"`
}
type W3N struct {
	B    int `json:"b"`
	in3N `json:"emb"`
}

type in4F struct {
	A  int    `json:"a"`
	Fn func() `json:"fn"`
}

type in4N struct {
	A  int    `json:"a"`
	Fn func() `json:"-"`
}

type W4F struct {
	B    int `json:"b"`
	in4F `json:"emb"`
}
type W4N struct {
	B    int `json:"b"`
	in4N `json:"emb"`
}

type in5F struct {
	A  int    `json:"a"`
	Fn func() `json:"fn"`
}

type in5N struct {
	A  int    `json:"a"`
	Fn func() `json:"-"`
}

type W5F struct {
	B    int `json:"b"`
	in5F `json:"-"`
}
type W5N struct {
	B    int `json:"b"`
	in5N `json:"-"`
}

type in6F struct {
	A  int    `json:"a"`
	Fn func() `json:"fn"`
}

type in6N struct {
	A  int    `json:"a"`
	Fn func() `json:"-"`
}

type W6F struct {
	B    int `json:"b"`
	in6F `json:"-"`
}
type W6N struct {
	B    int `json:"b"`
	in6N `json:"-"`
}

type in7F struct {
	A  int      `json:"a"`
	Fn chan int `json:"fn"`
}

type in7N struct {
	A  int      `json:"a"`
	Fn chan int `json:"-"`
}

type W7F struct {
	B int `json:"b"`
	in7F
}
type W7N struct {
	B int `json:"b"`
	in7N
}

type in8F struct {
	A  int      `json:"a"`
	Fn chan int `json:"fn"`
}

type in8N struct {
	A  int      `json:"a"`
	Fn chan int `json:"-"`
}

type W8F struct {
	B int `json:"b"`
	in8F
}
type W8N struct {
	B int `json:"b"`
	in8N
}

type in9F struct {
	A  int      `json:"a"`
	Fn chan int `json:"fn"`
}

type in9N struct {
	A  int      `json:"a"`
	Fn chan int `json:"-"`
}

type W9F struct {
	B    int `json:"b"`
	in9F `json:"emb"`
}
type W9N struct {
	B    int `json:"b"`
	in9N `json:"emb"`
}

type in10F struct {
	A  int      `json:"a"`
	Fn chan int `json:"fn"`
}

type in10N struct {
	A  int      `json:"a"`
	Fn chan int `json:"-"`
}

type W10F struct {
	B     int `json:"b"`
	in10F `json:"emb"`
}
type W10N struct {
	B     int `json:"b"`
	in10N `json:"emb"`
}

type in11F struct {
	A  int      `json:"a"`
	Fn chan int `json:"fn"`
}

type in11N struct {
	A  int      `json:"a"`
	Fn chan int `json:"-"`
}

type W11F struct {
	B     int `json:"b"`
	in11F `json:"-"`
}
type W11N struct {
	B     int `json:"b"`
	in11N `json:"-"`
}

type in12F struct {
	A  int      `json:"a"`
	Fn chan int `json:"fn"`
}

type in12N struct {
	A  int      `json:"a"`
	Fn chan int `json:"-"`
}

type W12F struct {
	B     int `json:"b"`
	in12F `json:"-"`
}
type W12N struct {
	B     int `json:"b"`
	in12N `json:"-"`
}

type in13F struct {
	A  int         `json:"a"`
	Fn interface{} `json:"fn"`
}

type in13N struct {
	A  int         `json:"a"`
	Fn interface{} `json:"-"`
}

type W13F struct {
	B int `json:"b"`
	in13F
}
type W13N struct {
	B int `json:"b"`
	in13N
}

type in14F struct {
	A  int         `json:"a"`
	Fn interface{} `json:"fn"`
}

type in14N struct {
	A  int         `json:"a"`
	Fn interface{} `json:"-"`
}

type W14F struct {
	B int `json:"b"`
	in14F
}
type W14N struct {
	B int `json:"b"`
	in14N
}

type in15F struct {
	A  int         `json:"a"`
	Fn interface{} `json:"fn"`
}

type in15N struct {
	A  int         `json:"a"`
	Fn interface{} `json:"-"`
}

type W15F struct {
	B     int `json:"b"`
	in15F `json:"emb"`
}
type W15N struct {
	B     int `json:"b"`
	in15N `json:"emb"`
}

type in16F struct {
	A  int         `json:"a"`
	Fn interface{} `json:"fn"`
}

type in16N struct {
	A  int         `json:"a"`
	Fn interface{} `json:"-"`
}

type W16F struct {
	B     int `json:"b"`
	in16F `json:"emb"`
}
type W16N struct {
	B     int `json:"b"`
	in16N `json:"emb"`
}

type in17F struct {
	A  int         `json:"a"`
	Fn interface{} `json:"fn"`
}

type in17N struct {
	A  int         `json:"a"`
	Fn interface{} `json:"-"`
}

type W17F struct {
	B     int `json:"b"`
	in17F `json:"-"`
}
type W17N struct {
	B     int `json:"b"`
	in17N `json:"-"`
}

type in18F struct {
	A  int         `json:"a"`
	Fn interface{} `json:"fn"`
}

type in18N struct {
	A  int         `json:"a"`
	Fn interface{} `json:"-"`
}

type W18F struct {
	B     int `json:"b"`
	in18F `json:"-"`
}
type W18N struct {
	B     int `json:"b"`
	in18N `json:"-"`
}

type in19F struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type in19N struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type W19F struct {
	B int `json:"b"`
	in19F
}
type W19N struct {
	B int `json:"b"`
	in19N
}

type in20F struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type in20N struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type W20F struct {
	B int `json:"b"`
	in20F
}
type W20N struct {
	B int `json:"b"`
	in20N
}

type in21F struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type in21N struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type W21F struct {
	B     int `json:"b"`
	in21F `json:"emb"`
}
type W21N struct {
	B     int `json:"b"`
	in21N `json:"emb"`
}

type in22F struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type in22N struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type W22F struct {
	B     int `json:"b"`
	in22F `json:"emb"`
}
type W22N struct {
	B     int `json:"b"`
	in22N `json:"emb"`
}

type in23F struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type in23N struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type W23F struct {
	B     int `json:"b"`
	in23F `json:"-"`
}
type W23N struct {
	B     int `json:"b"`
	in23N `json:"-"`
}

type in24F struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type in24N struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type W24F struct {
	B     int `json:"b"`
	in24F `json:"-"`
}
type W24N struct {
	B     int `json:"b"`
	in24N `json:"-"`
}

type in25F struct {
	A  int     `json:"a"`
	Fn *func() `json:"fn"`
}

type in25N struct {
	A  int     `json:"a"`
	Fn *func() `json:"-"`
}

type W25F struct {
	B int `json:"b"`
	in25F
}
type W25N struct {
	B int `json:"b"`
	in25N
}

type in26F struct {
	A  int     `json:"a"`
	Fn *func() `json:"fn"`
}

type in26N struct {
	A  int     `json:"a"`
	Fn *func() `json:"-"`
}

type W26F struct {
	B int `json:"b"`
	in26F
}
type W26N struct {
	B int `json:"b"`
	in26N
}

type in27F struct {
	A  int     `json:"a"`
	Fn *func() `json:"fn"`
}

type in27N struct {
	A  int     `json:"a"`
	Fn *func() `json:"-"`
}

type W27F struct {
	B     int `json:"b"`
	in27F `json:"emb"`
}
type W27N struct {
	B     int `json:"b"`
	in27N `json:"emb"`
}

type in28F struct {
	A  int     `json:"a"`
	Fn *func() `json:"fn"`
}

type in28N struct {
	A  int     `json:"a"`
	Fn *func() `json:"-"`
}

type W28F struct {
	B     int `json:"b"`
	in28F `json:"emb"`
}
type W28N struct {
	B     int `json:"b"`
	in28N `json:"emb"`
}

type in29F struct {
	A  int     `json:"a"`
	Fn *func() `json:"fn"`
}

type in29N struct {
	A  int     `json:"a"`
	Fn *func() `json:"-"`
}

type W29F struct {
	B     int `json:"b"`
	in29F `json:"-"`
}
type W29N struct {
	B     int `json:"b"`
	in29N `json:"-"`
}

type in30F struct {
	A  int     `json:"a"`
	Fn *func() `json:"fn"`
}

type in30N struct {
	A  int     `json:"a"`
	Fn *func() `json:"-"`
}

type W30F struct {
	B     int `json:"b"`
	in30F `json:"-"`
}
type W30N struct {
	B     int `json:"b"`
	in30N `json:"-"`
}

type In31F struct {
	A  int    `json:"a"`
	Fn func() `json:"fn"`
}

type In31N struct {
	A  int    `json:"a"`
	Fn func() `json:"-"`
}

type W31F struct {
	B int `json:"b"`
	In31F
}
type W31N struct {
	B int `json:"b"`
	In31N
}

type In32F struct {
	A  int    `json:"a"`
	Fn func() `json:"fn"`
}

type In32N struct {
	A  int    `json:"a"`
	Fn func() `json:"-"`
}

type W32F struct {
	B int `json:"b"`
	In32F
}
type W32N struct {
	B int `json:"b"`
	In32N
}

type In33F struct {
	A  int    `json:"a"`
	Fn func() `json:"fn"`
}

type In33N struct {
	A  int    `json:"a"`
	Fn func() `json:"-"`
}

type W33F struct {
	B     int `json:"b"`
	In33F `json:"emb"`
}
type W33N struct {
	B     int `json:"b"`
	In33N `json:"emb"`
}

type In34F struct {
	A  int    `json:"a"`
	Fn func() `json:"fn"`
}

type In34N struct {
	A  int    `json:"a"`
	Fn func() `json:"-"`
}

type W34F struct {
	B     int `json:"b"`
	In34F `json:"emb"`
}
type W34N struct {
	B     int `json:"b"`
	In34N `json:"emb"`
}

type In35F struct {
	A  int    `json:"a"`
	Fn func() `json:"fn"`
}

type In35N struct {
	A  int    `json:"a"`
	Fn func() `json:"-"`
}

type W35F struct {
	B     int `json:"b"`
	In35F `json:"-"`
}
type W35N struct {
	B     int `json:"b"`
	In35N `json:"-"`
}

type In36F struct {
	A  int    `json:"a"`
	Fn func() `json:"fn"`
}

type In36N struct {
	A  int    `json:"a"`
	Fn func() `json:"-"`
}

type W36F struct {
	B     int `json:"b"`
	In36F `json:"-"`
}
type W36N struct {
	B     int `json:"b"`
	In36N `json:"-"`
}

type In37F struct {
	A  int      `json:"a"`
	Fn chan int `json:"fn"`
}

type In37N struct {
	A  int      `json:"a"`
	Fn chan int `json:"-"`
}

type W37F struct {
	B int `json:"b"`
	In37F
}
type W37N struct {
	B int `json:"b"`
	In37N
}

type In38F struct {
	A  int      `json:"a"`
	Fn chan int `json:"fn"`
}

type In38N struct {
	A  int      `json:"a"`
	Fn chan int `json:"-"`
}

type W38F struct {
	B int `json:"b"`
	In38F
}
type W38N struct {
	B int `json:"b"`
	In38N
}

type In39F struct {
	A  int      `json:"a"`
	Fn chan int `json:"fn"`
}

type In39N struct {
	A  int      `json:"a"`
	Fn chan int `json:"-"`
}

type W39F struct {
	B     int `json:"b"`
	In39F `json:"emb"`
}
type W39N struct {
	B     int `json:"b"`
	In39N `json:"emb"`
}

type In40F struct {
	A  int      `json:"a"`
	Fn chan int `json:"fn"`
}

type In40N struct {
	A  int      `json:"a"`
	Fn chan int `json:"-"`
}

type W40F struct {
	B     int `json:"b"`
	In40F `json:"emb"`
}
type W40N struct {
	B     int `json:"b"`
	In40N `json:"emb"`
}

type In41F struct {
	A  int      `json:"a"`
	Fn chan int `json:"fn"`
}

type In41N struct {
	A  int      `json:"a"`
	Fn chan int `json:"-"`
}

type W41F struct {
	B     int `json:"b"`
	In41F `json:"-"`
}
type W41N struct {
	B     int `json:"b"`
	In41N `json:"-"`
}

type In42F struct {
	A  int      `json:"a"`
	Fn chan int `json:"fn"`
}

type In42N struct {
	A  int      `json:"a"`
	Fn chan int `json:"-"`
}

type W42F struct {
	B     int `json:"b"`
	In42F `json:"-"`
}
type W42N struct {
	B     int `json:"b"`
	In42N `json:"-"`
}

type In43F struct {
	A  int         `json:"a"`
	Fn interface{} `json:"fn"`
}

type In43N struct {
	A  int         `json:"a"`
	Fn interface{} `json:"-"`
}

type W43F struct {
	B int `json:"b"`
	In43F
}
type W43N struct {
	B int `json:"b"`
	In43N
}

type In44F struct {
	A  int         `json:"a"`
	Fn interface{} `json:"fn"`
}

type In44N struct {
	A  int         `json:"a"`
	Fn interface{} `json:"-"`
}

type W44F struct {
	B int `json:"b"`
	In44F
}
type W44N struct {
	B int `json:"b"`
	In44N
}

type In45F struct {
	A  int         `json:"a"`
	Fn interface{} `json:"fn"`
}

type In45N struct {
	A  int         `json:"a"`
	Fn interface{} `json:"-"`
}

type W45F struct {
	B     int `json:"b"`
	In45F `json:"emb"`
}
type W45N struct {
	B     int `json:"b"`
	In45N `json:"emb"`
}

type In46F struct {
	A  int         `json:"a"`
	Fn interface{} `json:"fn"`
}

type In46N struct {
	A  int         `json:"a"`
	Fn interface{} `json:"-"`
}

type W46F struct {
	B     int `json:"b"`
	In46F `json:"emb"`
}
type W46N struct {
	B     int `json:"b"`
	In46N `json:"emb"`
}

type In47F struct {
	A  int         `json:"a"`
	Fn interface{} `json:"fn"`
}

type In47N struct {
	A  int         `json:"a"`
	Fn interface{} `json:"-"`
}

type W47F struct {
	B     int `json:"b"`
	In47F `json:"-"`
}
type W47N struct {
	B     int `json:"b"`
	In47N `json:"-"`
}

type In48F struct {
	A  int         `json:"a"`
	Fn interface{} `json:"fn"`
}

type In48N struct {
	A  int         `json:"a"`
	Fn interface{} `json:"-"`
}

type W48F struct {
	B     int `json:"b"`
	In48F `json:"-"`
}
type W48N struct {
	B     int `json:"b"`
	In48N `json:"-"`
}

type In49F struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type In49N struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type W49F struct {
	B int `json:"b"`
	In49F
}
type W49N struct {
	B int `json:"b"`
	In49N
}

type In50F struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type In50N struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type W50F struct {
	B int `json:"b"`
	In50F
}
type W50N struct {
	B int `json:"b"`
	In50N
}

type In51F struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type In51N struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type W51F struct {
	B     int `json:"b"`
	In51F `json:"emb"`
}
type W51N struct {
	B     int `json:"b"`
	In51N `json:"emb"`
}

type In52F struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type In52N struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type W52F struct {
	B     int `json:"b"`
	In52F `json:"emb"`
}
type W52N struct {
	B     int `json:"b"`
	In52N `json:"emb"`
}

type In53F struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type In53N struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type W53F struct {
	B     int `json:"b"`
	In53F `json:"-"`
}
type W53N struct {
	B     int `json:"b"`
	In53N `json:"-"`
}

type In54F struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type In54N struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type W54F struct {
	B     int `json:"b"`
	In54F `json:"-"`
}
type W54N struct {
	B     int `json:"b"`
	In54N `json:"-"`
}

type In55F struct {
	A  int     `json:"a"`
	Fn *func() `json:"fn"`
}

type In55N struct {
	A  int     `json:"a"`
	Fn *func() `json:"-"`
}

type W55F struct {
	B int `json:"b"`
	In55F
}
type W55N struct {
	B int `json:"b"`
	In55N
}

type In56F struct {
	A  int     `json:"a"`
	Fn *func() `json:"fn"`
}

type In56N struct {
	A  int     `json:"a"`
	Fn *func() `json:"-"`
}

type W56F struct {
	B int `json:"b"`
	In56F
}
type W56N struct {
	B int `json:"b"`
	In56N
}

type In57F struct {
	A  int     `json:"a"`
	Fn *func() `json:"fn"`
}

type In57N struct {
	A  int     `json:"a"`
	Fn *func() `json:"-"`
}

type W57F struct {
	B     int `json:"b"`
	In57F `json:"emb"`
}
type W57N struct {
	B     int `json:"b"`
	In57N `json:"emb"`
}

type In58F struct {
	A  int     `json:"a"`
	Fn *func() `json:"fn"`
}

type In58N struct {
	A  int     `json:"a"`
	Fn *func() `json:"-"`
}

type W58F struct {
	B     int `json:"b"`
	In58F `json:"emb"`
}
type W58N struct {
	B     int `json:"b"`
	In58N `json:"emb"`
}

type In59F struct {
	A  int     `json:"a"`
	Fn *func() `json:"fn"`
}

type In59N struct {
	A  int     `json:"a"`
	Fn *func() `json:"-"`
}

type W59F struct {
	B     int `json:"b"`
	In59F `json:"-"`
}
type W59N struct {
	B     int `json:"b"`
	In59N `json:"-"`
}

type In60F struct {
	A  int     `json:"a"`
	Fn *func() `json:"fn"`
}

type In60N struct {
	A  int     `json:"a"`
	Fn *func() `json:"-"`
}

type W60F struct {
	B     int `json:"b"`
	In60F `json:"-"`
}
type W60N struct {
	B     int `json:"b"`
	In60N `json:"-"`
}

type in61F struct {
	A  int    `json:"a"`
	Fn func() `json:"fn"`
}

type in61N struct {
	A  int    `json:"a"`
	Fn func() `json:"-"`
}

type W61F struct {
	B int `json:"b"`
	*in61F
}
type W61N struct {
	B int `json:"b"`
	*in61N
}

type in62F struct {
	A  int    `json:"a"`
	Fn func() `json:"fn"`
}

type in62N struct {
	A  int    `json:"a"`
	Fn func() `json:"-"`
}

type W62F struct {
	B int `json:"b"`
	*in62F
}
type W62N struct {
	B int `json:"b"`
	*in62N
}

type in63F struct {
	A  int    `json:"a"`
	Fn func() `json:"fn"`
}

type in63N struct {
	A  int    `json:"a"`
	Fn func() `json:"-"`
}

type W63F struct {
	B      int `json:"b"`
	*in63F `json:"emb"`
}
type W63N struct {
	B      int `json:"b"`
	*in63N `json:"emb"`
}

type in64F struct {
	A  int    `json:"a"`
	Fn func() `json:"fn"`
}

type in64N struct {
	A  int    `json:"a"`
	Fn func() `json:"-"`
}

type W64F struct {
	B      int `json:"b"`
	*in64F `json:"emb"`
}
type W64N struct {
	B      int `json:"b"`
	*in64N `json:"emb"`
}

type in65F struct {
	A  int    `json:"a"`
	Fn func() `json:"fn"`
}

type in65N struct {
	A  int    `json:"a"`
	Fn func() `json:"-"`
}

type W65F struct {
	B      int `json:"b"`
	*in65F `json:"-"`
}
type W65N struct {
	B      int `json:"b"`
	*in65N `json:"-"`
}

type in66F struct {
	A  int    `json:"a"`
	Fn func() `json:"fn"`
}

type in66N struct {
	A  int    `json:"a"`
	Fn func() `json:"-"`
}

type W66F struct {
	B      int `json:"b"`
	*in66F `json:"-"`
}
type W66N struct {
	B      int `json:"b"`
	*in66N `json:"-"`
}

type in67F struct {
	A  int      `json:"a"`
	Fn chan int `json:"fn"`
}

type in67N struct {
	A  int      `json:"a"`
	Fn chan int `json:"-"`
}

type W67F struct {
	B int `json:"b"`
	*in67F
}
type W67N struct {
	B int `json:"b"`
	*in67N
}

type in68F struct {
	A  int      `json:"a"`
	Fn chan int `json:"fn"`
}

type in68N struct {
	A  int      `json:"a"`
	Fn chan int `json:"-"`
}

type W68F struct {
	B int `json:"b"`
	*in68F
}
type W68N struct {
	B int `json:"b"`
	*in68N
}

type in69F struct {
	A  int      `json:"a"`
	Fn chan int `json:"fn"`
}

type in69N struct {
	A  int      `json:"a"`
	Fn chan int `json:"-"`
}

type W69F struct {
	B      int `json:"b"`
	*in69F `json:"emb"`
}
type W69N struct {
	B      int `json:"b"`
	*in69N `json:"emb"`
}

type in70F struct {
	A  int      `json:"a"`
	Fn chan int `json:"fn"`
}

type in70N struct {
	A  int      `json:"a"`
	Fn chan int `json:"-"`
}

type W70F struct {
	B      int `json:"b"`
	*in70F `json:"emb"`
}
type W70N struct {
	B      int `json:"b"`
	*in70N `json:"emb"`
}

type in71F struct {
	A  int      `json:"a"`
	Fn chan int `json:"fn"`
}

type in71N struct {
	A  int      `json:"a"`
	Fn chan int `json:"-"`
}

type W71F struct {
	B      int `json:"b"`
	*in71F `json:"-"`
}
type W71N struct {
	B      int `json:"b"`
	*in71N `json:"-"`
}

type in72F struct {
	A  int      `json:"a"`
	Fn chan int `json:"fn"`
}

type in72N struct {
	A  int      `json:"a"`
	Fn chan int `json:"-"`
}

type W72F struct {
	B      int `json:"b"`
	*in72F `json:"-"`
}
type W72N struct {
	B      int `json:"b"`
	*in72N `json:"-"`
}

type in73F struct {
	A  int         `json:"a"`
	Fn interface{} `json:"fn"`
}

type in73N struct {
	A  int         `json:"a"`
	Fn interface{} `json:"-"`
}

type W73F struct {
	B int `json:"b"`
	*in73F
}
type W73N struct {
	B int `json:"b"`
	*in73N
}

type in74F struct {
	A  int         `json:"a"`
	Fn interface{} `json:"fn"`
}

type in74N struct {
	A  int         `json:"a"`
	Fn interface{} `json:"-"`
}

type W74F struct {
	B int `json:"b"`
	*in74F
}
type W74N struct {
	B int `json:"b"`
	*in74N
}

type in75F struct {
	A  int         `json:"a"`
	Fn interface{} `json:"fn"`
}

type in75N struct {
	A  int         `json:"a"`
	Fn interface{} `json:"-"`
}

type W75F struct {
	B      int `json:"b"`
	*in75F `json:"emb"`
}
type W75N struct {
	B      int `json:"b"`
	*in75N `json:"emb"`
}

type in76F struct {
	A  int         `json:"a"`
	Fn interface{} `json:"fn"`
}

type in76N struct {
	A  int         `json:"a"`
	Fn interface{} `json:"-"`
}

type W76F struct {
	B      int `json:"b"`
	*in76F `json:"emb"`
}
type W76N struct {
	B      int `json:"b"`
	*in76N `json:"emb"`
}

type in77F struct {
	A  int         `json:"a"`
	Fn interface{} `json:"fn"`
}

type in77N struct {
	A  int         `json:"a"`
	Fn interface{} `json:"-"`
}

type W77F struct {
	B      int `json:"b"`
	*in77F `json:"-"`
}
type W77N struct {
	B      int `json:"b"`
	*in77N `json:"-"`
}

type in78F struct {
	A  int         `json:"a"`
	Fn interface{} `json:"fn"`
}

type in78N struct {
	A  int         `json:"a"`
	Fn interface{} `json:"-"`
}

type W78F struct {
	B      int `json:"b"`
	*in78F `json:"-"`
}
type W78N struct {
	B      int `json:"b"`
	*in78N `json:"-"`
}

type in79F struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type in79N struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type W79F struct {
	B int `json:"b"`
	*in79F
}
type W79N struct {
	B int `json:"b"`
	*in79N
}

type in80F struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type in80N struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type W80F struct {
	B int `json:"b"`
	*in80F
}
type W80N struct {
	B int `json:"b"`
	*in80N
}

type in81F struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type in81N struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type W81F struct {
	B      int `json:"b"`
	*in81F `json:"emb"`
}
type W81N struct {
	B      int `json:"b"`
	*in81N `json:"emb"`
}

type in82F struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type in82N struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type W82F struct {
	B      int `json:"b"`
	*in82F `json:"emb"`
}
type W82N struct {
	B      int `json:"b"`
	*in82N `json:"emb"`
}

type in83F struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type in83N struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type W83F struct {
	B      int `json:"b"`
	*in83F `json:"-"`
}
type W83N struct {
	B      int `json:"b"`
	*in83N `json:"-"`
}

type in84F struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type in84N struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type W84F struct {
	B      int `json:"b"`
	*in84F `json:"-"`
}
type W84N struct {
	B      int `json:"b"`
	*in84N `json:"-"`
}

type in85F struct {
	A  int     `json:"a"`
	Fn *func() `json:"fn"`
}

type in85N struct {
	A  int     `json:"a"`
	Fn *func() `json:"-"`
}

type W85F struct {
	B int `json:"b"`
	*in85F
}
type W85N struct {
	B int `json:"b"`
	*in85N
}

type in86F struct {
	A  int     `json:"a"`
	Fn *func() `json:"fn"`
}

type in86N struct {
	A  int     `json:"a"`
	Fn *func() `json:"-"`
}

type W86F struct {
	B int `json:"b"`
	*in86F
}
type W86N struct {
	B int `json:"b"`
	*in86N
}

type in87F struct {
	A  int     `json:"a"`
	Fn *func() `json:"fn"`
}

type in87N struct {
	A  int     `json:"a"`
	Fn *func() `json:"-"`
}

type W87F struct {
	B      int `json:"b"`
	*in87F `json:"emb"`
}
type W87N struct {
	B      int `json:"b"`
	*in87N `json:"emb"`
}

type in88F struct {
	A  int     `json:"a"`
	Fn *func() `json:"fn"`
}

type in88N struct {
	A  int     `json:"a"`
	Fn *func() `json:"-"`
}

type W88F struct {
	B      int `json:"b"`
	*in88F `json:"emb"`
}
type W88N struct {
	B      int `json:"b"`
	*in88N `json:"emb"`
}

type in89F struct {
	A  int     `json:"a"`
	Fn *func() `json:"fn"`
}

type in89N struct {
	A  int     `json:"a"`
	Fn *func() `json:"-"`
}

type W89F struct {
	B      int `json:"b"`
	*in89F `json:"-"`
}
type W89N struct {
	B      int `json:"b"`
	*in89N `json:"-"`
}

type in90F struct {
	A  int     `json:"a"`
	Fn *func() `json:"fn"`
}

type in90N struct {
	A  int     `json:"a"`
	Fn *func() `json:"-"`
}

type W90F struct {
	B      int `json:"b"`
	*in90F `json:"-"`
}
type W90N struct {
	B      int `json:"b"`
	*in90N `json:"-"`
}

type In91F struct {
	A  int    `json:"a"`
	Fn func() `json:"fn"`
}

type In91N struct {
	A  int    `json:"a"`
	Fn func() `json:"-"`
}

type W91F struct {
	B int `json:"b"`
	*In91F
}
type W91N struct {
	B int `json:"b"`
	*In91N
}

type In92F struct {
	A  int    `json:"a"`
	Fn func() `json:"fn"`
}

type In92N struct {
	A  int    `json:"a"`
	Fn func() `json:"-"`
}

type W92F struct {
	B int `json:"b"`
	*In92F
}
type W92N struct {
	B int `json:"b"`
	*In92N
}

type In93F struct {
	A  int    `json:"a"`
	Fn func() `json:"fn"`
}

type In93N struct {
	A  int    `json:"a"`
	Fn func() `json:"-"`
}

type W93F struct {
	B      int `json:"b"`
	*In93F `json:"emb"`
}
type W93N struct {
	B      int `json:"b"`
	*In93N `json:"emb"`
}

type In94F struct {
	A  int    `json:"a"`
	Fn func() `json:"fn"`
}

type In94N struct {
	A  int    `json:"a"`
	Fn func() `json:"-"`
}

type W94F struct {
	B      int `json:"b"`
	*In94F `json:"emb"`
}
type W94N struct {
	B      int `json:"b"`
	*In94N `json:"emb"`
}

type In95F struct {
	A  int    `json:"a"`
	Fn func() `json:"fn"`
}

type In95N struct {
	A  int    `json:"a"`
	Fn func() `json:"-"`
}

type W95F struct {
	B      int `json:"b"`
	*In95F `json:"-"`
}
type W95N struct {
	B      int `json:"b"`
	*In95N `json:"-"`
}

type In96F struct {
	A  int    `json:"a"`
	Fn func() `json:"fn"`
}

type In96N struct {
	A  int    `json:"a"`
	Fn func() `json:"-"`
}

type W96F struct {
	B      int `json:"b"`
	*In96F `json:"-"`
}
type W96N struct {
	B      int `json:"b"`
	*In96N `json:"-"`
}

type In97F struct {
	A  int      `json:"a"`
	Fn chan int `json:"fn"`
}

type In97N struct {
	A  int      `json:"a"`
	Fn chan int `json:"-"`
}

type W97F struct {
	B int `json:"b"`
	*In97F
}
type W97N struct {
	B int `json:"b"`
	*In97N
}

type In98F struct {
	A  int      `json:"a"`
	Fn chan int `json:"fn"`
}

type In98N struct {
	A  int      `json:"a"`
	Fn chan int `json:"-"`
}

type W98F struct {
	B int `json:"b"`
	*In98F
}
type W98N struct {
	B int `json:"b"`
	*In98N
}

type In99F struct {
	A  int      `json:"a"`
	Fn chan int `json:"fn"`
}

type In99N struct {
	A  int      `json:"a"`
	Fn chan int `json:"-"`
}

type W99F struct {
	B      int `json:"b"`
	*In99F `json:"emb"`
}
type W99N struct {
	B      int `json:"b"`
	*In99N `json:"emb"`
}

type In100F struct {
	A  int      `json:"a"`
	Fn chan int `json:"fn"`
}

type In100N struct {
	A  int      `json:"a"`
	Fn chan int `json:"-"`
}

type W100F struct {
	B       int `json:"b"`
	*In100F `json:"emb"`
}
type W100N struct {
	B       int `json:"b"`
	*In100N `json:"emb"`
}

type In101F struct {
	A  int      `json:"a"`
	Fn chan int `json:"fn"`
}

type In101N struct {
	A  int      `json:"a"`
	Fn chan int `json:"-"`
}

type W101F struct {
	B       int `json:"b"`
	*In101F `json:"-"`
}
type W101N struct {
	B       int `json:"b"`
	*In101N `json:"-"`
}

type In102F struct {
	A  int      `json:"a"`
	Fn chan int `json:"fn"`
}

type In102N struct {
	A  int      `json:"a"`
	Fn chan int `json:"-"`
}

type W102F struct {
	B       int `json:"b"`
	*In102F `json:"-"`
}
type W102N struct {
	B       int `json:"b"`
	*In102N `json:"-"`
}

type In103F struct {
	A  int         `json:"a"`
	Fn interface{} `json:"fn"`
}

type In103N struct {
	A  int         `json:"a"`
	Fn interface{} `json:"-"`
}

type W103F struct {
	B int `json:"b"`
	*In103F
}
type W103N struct {
	B int `json:"b"`
	*In103N
}

type In104F struct {
	A  int         `json:"a"`
	Fn interface{} `json:"fn"`
}

type In104N struct {
	A  int         `json:"a"`
	Fn interface{} `json:"-"`
}

type W104F struct {
	B int `json:"b"`
	*In104F
}
type W104N struct {
	B int `json:"b"`
	*In104N
}

type In105F struct {
	A  int         `json:"a"`
	Fn interface{} `json:"fn"`
}

type In105N struct {
	A  int         `json:"a"`
	Fn interface{} `json:"-"`
}

type W105F struct {
	B       int `json:"b"`
	*In105F `json:"emb"`
}
type W105N struct {
	B       int `json:"b"`
	*In105N `json:"emb"`
}

type In106F struct {
	A  int         `json:"a"`
	Fn interface{} `json:"fn"`
}

type In106N struct {
	A  int         `json:"a"`
	Fn interface{} `json:"-"`
}

type W106F struct {
	B       int `json:"b"`
	*In106F `json:"emb"`
}
type W106N struct {
	B       int `json:"b"`
	*In106N `json:"emb"`
}

type In107F struct {
	A  int         `json:"a"`
	Fn interface{} `json:"fn"`
}

type In107N struct {
	A  int         `json:"a"`
	Fn interface{} `json:"-"`
}

type W107F struct {
	B       int `json:"b"`
	*In107F `json:"-"`
}
type W107N struct {
	B       int `json:"b"`
	*In107N `json:"-"`
}

type In108F struct {
	A  int         `json:"a"`
	Fn interface{} `json:"fn"`
}

type In108N struct {
	A  int         `json:"a"`
	Fn interface{} `json:"-"`
}

type W108F struct {
	B       int `json:"b"`
	*In108F `json:"-"`
}
type W108N struct {
	B       int `json:"b"`
	*In108N `json:"-"`
}

type In109F struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type In109N struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type W109F struct {
	B int `json:"b"`
	*In109F
}
type W109N struct {
	B int `json:"b"`
	*In109N
}

type In110F struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type In110N struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type W110F struct {
	B int `json:"b"`
	*In110F
}
type W110N struct {
	B int `json:"b"`
	*In110N
}

type In111F struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type In111N struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type W111F struct {
	B       int `json:"b"`
	*In111F `json:"emb"`
}
type W111N struct {
	B       int `json:"b"`
	*In111N `json:"emb"`
}

type In112F struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type In112N struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type W112F struct {
	B       int `json:"b"`
	*In112F `json:"emb"`
}
type W112N struct {
	B       int `json:"b"`
	*In112N `json:"emb"`
}

type In113F struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type In113N struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type W113F struct {
	B       int `json:"b"`
	*In113F `json:"-"`
}
type W113N struct {
	B       int `json:"b"`
	*In113N `json:"-"`
}

type In114F struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type In114N struct {
	A  int `json:"a"`
	Fn int `json:"fn"`
}

type W114F struct {
	B       int `json:"b"`
	*In114F `json:"-"`
}
type W114N struct {
	B       int `json:"b"`
	*In114N `json:"-"`
}

type In115F struct {
	A  int     `json:"a"`
	Fn *func() `json:"fn"`
}

type In115N struct {
	A  int     `json:"a"`
	Fn *func() `json:"-"`
}

type W115F struct {
	B int `json:"b"`
	*In115F
}
type W115N struct {
	B int `json:"b"`
	*In115N
}

type In116F struct {
	A  int     `json:"a"`
	Fn *func() `json:"fn"`
}

type In116N struct {
	A  int     `json:"a"`
	Fn *func() `json:"-"`
}

type W116F struct {
	B int `json:"b"`
	*In116F
}
type W116N struct {
	B int `json:"b"`
	*In116N
}

type In117F struct {
	A  int     `json:"a"`
	Fn *func() `json:"fn"`
}

type In117N struct {
	A  int     `json:"a"`
	Fn *func() `json:"-"`
}

type W117F struct {
	B       int `json:"b"`
	*In117F `json:"emb"`
}
type W117N struct {
	B       int `json:"b"`
	*In117N `json:"emb"`
}

type In118F struct {
	A  int     `json:"a"`
	Fn *func() `json:"fn"`
}

type In118N struct {
	A  int     `json:"a"`
	Fn *func() `json:"-"`
}

type W118F struct {
	B       int `json:"b"`
	*In118F `json:"emb"`
}
type W118N struct {
	B       int `json:"b"`
	*In118N `json:"emb"`
}

type In119F struct {
	A  int     `json:"a"`
	Fn *func() `json:"fn"`
}

type In119N struct {
	A  int     `json:"a"`
	Fn *func() `json:"-"`
}

type W119F struct {
	B       int `json:"b"`
	*In119F `json:"-"`
}
type W119N struct {
	B       int `json:"b"`
	*In119N `json:"-"`
}

type In120F struct {
	A  int     `json:"a"`
	Fn *func() `json:"fn"`
}

type In120N struct {
	A  int     `json:"a"`
	Fn *func() `json:"-"`
}

type W120F struct {
	B       int `json:"b"`
	*In120F `json:"-"`
}
type W120N struct {
	B       int `json:"b"`
	*In120N `json:"-"`
}

type r116vCase struct {
	name string
	fn   interface{}
	no   interface{}
}

func r116vCases() []r116vCase {
	var cs []r116vCase

	{
		f, nn := W1F{B: 1, in1F: in1F{A: 2, Fn: func() {}}}, W1N{B: 1, in1N: in1N{A: 2, Fn: func() {}}}
		name := "W1-value-func-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W1F{"k": {f}}, map[string][]W1N{"k": {nn}}},
		)
	}

	{
		f, nn := W2F{B: 1, in2F: in2F{A: 2, Fn: func() {}}}, W2N{B: 1, in2N: in2N{A: 2, Fn: func() {}}}
		name := "W2-ptrval-func-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W2F{"k": &f}, map[string]*W2N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W2F{&f}, []*W2N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W2F{f}, &[1]W2N{nn}},
		)
	}

	{
		f, nn := W3F{B: 1, in3F: in3F{A: 2, Fn: func() {}}}, W3N{B: 1, in3N: in3N{A: 2, Fn: func() {}}}
		name := "W3-value-func-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W3F{"k": {f}}, map[string][]W3N{"k": {nn}}},
		)
	}

	{
		f, nn := W4F{B: 1, in4F: in4F{A: 2, Fn: func() {}}}, W4N{B: 1, in4N: in4N{A: 2, Fn: func() {}}}
		name := "W4-ptrval-func-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W4F{"k": &f}, map[string]*W4N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W4F{&f}, []*W4N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W4F{f}, &[1]W4N{nn}},
		)
	}

	{
		f, nn := W5F{B: 1, in5F: in5F{A: 2, Fn: func() {}}}, W5N{B: 1, in5N: in5N{A: 2, Fn: func() {}}}
		name := "W5-value-func-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W5F{"k": {f}}, map[string][]W5N{"k": {nn}}},
		)
	}

	{
		f, nn := W6F{B: 1, in6F: in6F{A: 2, Fn: func() {}}}, W6N{B: 1, in6N: in6N{A: 2, Fn: func() {}}}
		name := "W6-ptrval-func-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W6F{"k": &f}, map[string]*W6N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W6F{&f}, []*W6N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W6F{f}, &[1]W6N{nn}},
		)
	}

	{
		f, nn := W7F{B: 1, in7F: in7F{A: 2, Fn: make(chan int)}}, W7N{B: 1, in7N: in7N{A: 2, Fn: make(chan int)}}
		name := "W7-value-chan-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W7F{"k": {f}}, map[string][]W7N{"k": {nn}}},
		)
	}

	{
		f, nn := W8F{B: 1, in8F: in8F{A: 2, Fn: make(chan int)}}, W8N{B: 1, in8N: in8N{A: 2, Fn: make(chan int)}}
		name := "W8-ptrval-chan-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W8F{"k": &f}, map[string]*W8N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W8F{&f}, []*W8N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W8F{f}, &[1]W8N{nn}},
		)
	}

	{
		f, nn := W9F{B: 1, in9F: in9F{A: 2, Fn: make(chan int)}}, W9N{B: 1, in9N: in9N{A: 2, Fn: make(chan int)}}
		name := "W9-value-chan-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W9F{"k": {f}}, map[string][]W9N{"k": {nn}}},
		)
	}

	{
		f, nn := W10F{B: 1, in10F: in10F{A: 2, Fn: make(chan int)}}, W10N{B: 1, in10N: in10N{A: 2, Fn: make(chan int)}}
		name := "W10-ptrval-chan-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W10F{"k": &f}, map[string]*W10N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W10F{&f}, []*W10N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W10F{f}, &[1]W10N{nn}},
		)
	}

	{
		f, nn := W11F{B: 1, in11F: in11F{A: 2, Fn: make(chan int)}}, W11N{B: 1, in11N: in11N{A: 2, Fn: make(chan int)}}
		name := "W11-value-chan-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W11F{"k": {f}}, map[string][]W11N{"k": {nn}}},
		)
	}

	{
		f, nn := W12F{B: 1, in12F: in12F{A: 2, Fn: make(chan int)}}, W12N{B: 1, in12N: in12N{A: 2, Fn: make(chan int)}}
		name := "W12-ptrval-chan-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W12F{"k": &f}, map[string]*W12N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W12F{&f}, []*W12N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W12F{f}, &[1]W12N{nn}},
		)
	}

	{
		f, nn := W13F{B: 1, in13F: in13F{A: 2, Fn: func() {}}}, W13N{B: 1, in13N: in13N{A: 2, Fn: func() {}}}
		name := "W13-value-ifacefn-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W13F{"k": {f}}, map[string][]W13N{"k": {nn}}},
		)
	}

	{
		f, nn := W14F{B: 1, in14F: in14F{A: 2, Fn: func() {}}}, W14N{B: 1, in14N: in14N{A: 2, Fn: func() {}}}
		name := "W14-ptrval-ifacefn-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W14F{"k": &f}, map[string]*W14N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W14F{&f}, []*W14N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W14F{f}, &[1]W14N{nn}},
		)
	}

	{
		f, nn := W15F{B: 1, in15F: in15F{A: 2, Fn: func() {}}}, W15N{B: 1, in15N: in15N{A: 2, Fn: func() {}}}
		name := "W15-value-ifacefn-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W15F{"k": {f}}, map[string][]W15N{"k": {nn}}},
		)
	}

	{
		f, nn := W16F{B: 1, in16F: in16F{A: 2, Fn: func() {}}}, W16N{B: 1, in16N: in16N{A: 2, Fn: func() {}}}
		name := "W16-ptrval-ifacefn-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W16F{"k": &f}, map[string]*W16N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W16F{&f}, []*W16N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W16F{f}, &[1]W16N{nn}},
		)
	}

	{
		f, nn := W17F{B: 1, in17F: in17F{A: 2, Fn: func() {}}}, W17N{B: 1, in17N: in17N{A: 2, Fn: func() {}}}
		name := "W17-value-ifacefn-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W17F{"k": {f}}, map[string][]W17N{"k": {nn}}},
		)
	}

	{
		f, nn := W18F{B: 1, in18F: in18F{A: 2, Fn: func() {}}}, W18N{B: 1, in18N: in18N{A: 2, Fn: func() {}}}
		name := "W18-ptrval-ifacefn-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W18F{"k": &f}, map[string]*W18N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W18F{&f}, []*W18N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W18F{f}, &[1]W18N{nn}},
		)
	}

	{
		f, nn := W19F{B: 1, in19F: in19F{A: 2, Fn: 3}}, W19N{B: 1, in19N: in19N{A: 2, Fn: 3}}
		name := "W19-value-plain-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W19F{"k": {f}}, map[string][]W19N{"k": {nn}}},
		)
	}

	{
		f, nn := W20F{B: 1, in20F: in20F{A: 2, Fn: 3}}, W20N{B: 1, in20N: in20N{A: 2, Fn: 3}}
		name := "W20-ptrval-plain-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W20F{"k": &f}, map[string]*W20N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W20F{&f}, []*W20N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W20F{f}, &[1]W20N{nn}},
		)
	}

	{
		f, nn := W21F{B: 1, in21F: in21F{A: 2, Fn: 3}}, W21N{B: 1, in21N: in21N{A: 2, Fn: 3}}
		name := "W21-value-plain-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W21F{"k": {f}}, map[string][]W21N{"k": {nn}}},
		)
	}

	{
		f, nn := W22F{B: 1, in22F: in22F{A: 2, Fn: 3}}, W22N{B: 1, in22N: in22N{A: 2, Fn: 3}}
		name := "W22-ptrval-plain-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W22F{"k": &f}, map[string]*W22N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W22F{&f}, []*W22N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W22F{f}, &[1]W22N{nn}},
		)
	}

	{
		f, nn := W23F{B: 1, in23F: in23F{A: 2, Fn: 3}}, W23N{B: 1, in23N: in23N{A: 2, Fn: 3}}
		name := "W23-value-plain-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W23F{"k": {f}}, map[string][]W23N{"k": {nn}}},
		)
	}

	{
		f, nn := W24F{B: 1, in24F: in24F{A: 2, Fn: 3}}, W24N{B: 1, in24N: in24N{A: 2, Fn: 3}}
		name := "W24-ptrval-plain-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W24F{"k": &f}, map[string]*W24N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W24F{&f}, []*W24N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W24F{f}, &[1]W24N{nn}},
		)
	}

	{
		f, nn := W25F{B: 1, in25F: in25F{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}, W25N{B: 1, in25N: in25N{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}
		name := "W25-value-ptrfn-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W25F{"k": {f}}, map[string][]W25N{"k": {nn}}},
		)
	}

	{
		f, nn := W26F{B: 1, in26F: in26F{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}, W26N{B: 1, in26N: in26N{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}
		name := "W26-ptrval-ptrfn-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W26F{"k": &f}, map[string]*W26N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W26F{&f}, []*W26N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W26F{f}, &[1]W26N{nn}},
		)
	}

	{
		f, nn := W27F{B: 1, in27F: in27F{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}, W27N{B: 1, in27N: in27N{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}
		name := "W27-value-ptrfn-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W27F{"k": {f}}, map[string][]W27N{"k": {nn}}},
		)
	}

	{
		f, nn := W28F{B: 1, in28F: in28F{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}, W28N{B: 1, in28N: in28N{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}
		name := "W28-ptrval-ptrfn-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W28F{"k": &f}, map[string]*W28N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W28F{&f}, []*W28N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W28F{f}, &[1]W28N{nn}},
		)
	}

	{
		f, nn := W29F{B: 1, in29F: in29F{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}, W29N{B: 1, in29N: in29N{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}
		name := "W29-value-ptrfn-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W29F{"k": {f}}, map[string][]W29N{"k": {nn}}},
		)
	}

	{
		f, nn := W30F{B: 1, in30F: in30F{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}, W30N{B: 1, in30N: in30N{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}
		name := "W30-ptrval-ptrfn-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W30F{"k": &f}, map[string]*W30N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W30F{&f}, []*W30N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W30F{f}, &[1]W30N{nn}},
		)
	}

	{
		f, nn := W31F{B: 1, In31F: In31F{A: 2, Fn: func() {}}}, W31N{B: 1, In31N: In31N{A: 2, Fn: func() {}}}
		name := "W31-value-func-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W31F{"k": {f}}, map[string][]W31N{"k": {nn}}},
		)
	}

	{
		f, nn := W32F{B: 1, In32F: In32F{A: 2, Fn: func() {}}}, W32N{B: 1, In32N: In32N{A: 2, Fn: func() {}}}
		name := "W32-ptrval-func-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W32F{"k": &f}, map[string]*W32N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W32F{&f}, []*W32N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W32F{f}, &[1]W32N{nn}},
		)
	}

	{
		f, nn := W33F{B: 1, In33F: In33F{A: 2, Fn: func() {}}}, W33N{B: 1, In33N: In33N{A: 2, Fn: func() {}}}
		name := "W33-value-func-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W33F{"k": {f}}, map[string][]W33N{"k": {nn}}},
		)
	}

	{
		f, nn := W34F{B: 1, In34F: In34F{A: 2, Fn: func() {}}}, W34N{B: 1, In34N: In34N{A: 2, Fn: func() {}}}
		name := "W34-ptrval-func-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W34F{"k": &f}, map[string]*W34N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W34F{&f}, []*W34N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W34F{f}, &[1]W34N{nn}},
		)
	}

	{
		f, nn := W35F{B: 1, In35F: In35F{A: 2, Fn: func() {}}}, W35N{B: 1, In35N: In35N{A: 2, Fn: func() {}}}
		name := "W35-value-func-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W35F{"k": {f}}, map[string][]W35N{"k": {nn}}},
		)
	}

	{
		f, nn := W36F{B: 1, In36F: In36F{A: 2, Fn: func() {}}}, W36N{B: 1, In36N: In36N{A: 2, Fn: func() {}}}
		name := "W36-ptrval-func-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W36F{"k": &f}, map[string]*W36N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W36F{&f}, []*W36N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W36F{f}, &[1]W36N{nn}},
		)
	}

	{
		f, nn := W37F{B: 1, In37F: In37F{A: 2, Fn: make(chan int)}}, W37N{B: 1, In37N: In37N{A: 2, Fn: make(chan int)}}
		name := "W37-value-chan-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W37F{"k": {f}}, map[string][]W37N{"k": {nn}}},
		)
	}

	{
		f, nn := W38F{B: 1, In38F: In38F{A: 2, Fn: make(chan int)}}, W38N{B: 1, In38N: In38N{A: 2, Fn: make(chan int)}}
		name := "W38-ptrval-chan-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W38F{"k": &f}, map[string]*W38N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W38F{&f}, []*W38N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W38F{f}, &[1]W38N{nn}},
		)
	}

	{
		f, nn := W39F{B: 1, In39F: In39F{A: 2, Fn: make(chan int)}}, W39N{B: 1, In39N: In39N{A: 2, Fn: make(chan int)}}
		name := "W39-value-chan-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W39F{"k": {f}}, map[string][]W39N{"k": {nn}}},
		)
	}

	{
		f, nn := W40F{B: 1, In40F: In40F{A: 2, Fn: make(chan int)}}, W40N{B: 1, In40N: In40N{A: 2, Fn: make(chan int)}}
		name := "W40-ptrval-chan-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W40F{"k": &f}, map[string]*W40N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W40F{&f}, []*W40N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W40F{f}, &[1]W40N{nn}},
		)
	}

	{
		f, nn := W41F{B: 1, In41F: In41F{A: 2, Fn: make(chan int)}}, W41N{B: 1, In41N: In41N{A: 2, Fn: make(chan int)}}
		name := "W41-value-chan-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W41F{"k": {f}}, map[string][]W41N{"k": {nn}}},
		)
	}

	{
		f, nn := W42F{B: 1, In42F: In42F{A: 2, Fn: make(chan int)}}, W42N{B: 1, In42N: In42N{A: 2, Fn: make(chan int)}}
		name := "W42-ptrval-chan-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W42F{"k": &f}, map[string]*W42N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W42F{&f}, []*W42N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W42F{f}, &[1]W42N{nn}},
		)
	}

	{
		f, nn := W43F{B: 1, In43F: In43F{A: 2, Fn: func() {}}}, W43N{B: 1, In43N: In43N{A: 2, Fn: func() {}}}
		name := "W43-value-ifacefn-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W43F{"k": {f}}, map[string][]W43N{"k": {nn}}},
		)
	}

	{
		f, nn := W44F{B: 1, In44F: In44F{A: 2, Fn: func() {}}}, W44N{B: 1, In44N: In44N{A: 2, Fn: func() {}}}
		name := "W44-ptrval-ifacefn-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W44F{"k": &f}, map[string]*W44N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W44F{&f}, []*W44N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W44F{f}, &[1]W44N{nn}},
		)
	}

	{
		f, nn := W45F{B: 1, In45F: In45F{A: 2, Fn: func() {}}}, W45N{B: 1, In45N: In45N{A: 2, Fn: func() {}}}
		name := "W45-value-ifacefn-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W45F{"k": {f}}, map[string][]W45N{"k": {nn}}},
		)
	}

	{
		f, nn := W46F{B: 1, In46F: In46F{A: 2, Fn: func() {}}}, W46N{B: 1, In46N: In46N{A: 2, Fn: func() {}}}
		name := "W46-ptrval-ifacefn-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W46F{"k": &f}, map[string]*W46N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W46F{&f}, []*W46N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W46F{f}, &[1]W46N{nn}},
		)
	}

	{
		f, nn := W47F{B: 1, In47F: In47F{A: 2, Fn: func() {}}}, W47N{B: 1, In47N: In47N{A: 2, Fn: func() {}}}
		name := "W47-value-ifacefn-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W47F{"k": {f}}, map[string][]W47N{"k": {nn}}},
		)
	}

	{
		f, nn := W48F{B: 1, In48F: In48F{A: 2, Fn: func() {}}}, W48N{B: 1, In48N: In48N{A: 2, Fn: func() {}}}
		name := "W48-ptrval-ifacefn-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W48F{"k": &f}, map[string]*W48N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W48F{&f}, []*W48N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W48F{f}, &[1]W48N{nn}},
		)
	}

	{
		f, nn := W49F{B: 1, In49F: In49F{A: 2, Fn: 3}}, W49N{B: 1, In49N: In49N{A: 2, Fn: 3}}
		name := "W49-value-plain-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W49F{"k": {f}}, map[string][]W49N{"k": {nn}}},
		)
	}

	{
		f, nn := W50F{B: 1, In50F: In50F{A: 2, Fn: 3}}, W50N{B: 1, In50N: In50N{A: 2, Fn: 3}}
		name := "W50-ptrval-plain-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W50F{"k": &f}, map[string]*W50N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W50F{&f}, []*W50N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W50F{f}, &[1]W50N{nn}},
		)
	}

	{
		f, nn := W51F{B: 1, In51F: In51F{A: 2, Fn: 3}}, W51N{B: 1, In51N: In51N{A: 2, Fn: 3}}
		name := "W51-value-plain-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W51F{"k": {f}}, map[string][]W51N{"k": {nn}}},
		)
	}

	{
		f, nn := W52F{B: 1, In52F: In52F{A: 2, Fn: 3}}, W52N{B: 1, In52N: In52N{A: 2, Fn: 3}}
		name := "W52-ptrval-plain-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W52F{"k": &f}, map[string]*W52N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W52F{&f}, []*W52N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W52F{f}, &[1]W52N{nn}},
		)
	}

	{
		f, nn := W53F{B: 1, In53F: In53F{A: 2, Fn: 3}}, W53N{B: 1, In53N: In53N{A: 2, Fn: 3}}
		name := "W53-value-plain-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W53F{"k": {f}}, map[string][]W53N{"k": {nn}}},
		)
	}

	{
		f, nn := W54F{B: 1, In54F: In54F{A: 2, Fn: 3}}, W54N{B: 1, In54N: In54N{A: 2, Fn: 3}}
		name := "W54-ptrval-plain-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W54F{"k": &f}, map[string]*W54N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W54F{&f}, []*W54N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W54F{f}, &[1]W54N{nn}},
		)
	}

	{
		f, nn := W55F{B: 1, In55F: In55F{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}, W55N{B: 1, In55N: In55N{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}
		name := "W55-value-ptrfn-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W55F{"k": {f}}, map[string][]W55N{"k": {nn}}},
		)
	}

	{
		f, nn := W56F{B: 1, In56F: In56F{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}, W56N{B: 1, In56N: In56N{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}
		name := "W56-ptrval-ptrfn-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W56F{"k": &f}, map[string]*W56N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W56F{&f}, []*W56N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W56F{f}, &[1]W56N{nn}},
		)
	}

	{
		f, nn := W57F{B: 1, In57F: In57F{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}, W57N{B: 1, In57N: In57N{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}
		name := "W57-value-ptrfn-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W57F{"k": {f}}, map[string][]W57N{"k": {nn}}},
		)
	}

	{
		f, nn := W58F{B: 1, In58F: In58F{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}, W58N{B: 1, In58N: In58N{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}
		name := "W58-ptrval-ptrfn-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W58F{"k": &f}, map[string]*W58N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W58F{&f}, []*W58N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W58F{f}, &[1]W58N{nn}},
		)
	}

	{
		f, nn := W59F{B: 1, In59F: In59F{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}, W59N{B: 1, In59N: In59N{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}
		name := "W59-value-ptrfn-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W59F{"k": {f}}, map[string][]W59N{"k": {nn}}},
		)
	}

	{
		f, nn := W60F{B: 1, In60F: In60F{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}, W60N{B: 1, In60N: In60N{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}
		name := "W60-ptrval-ptrfn-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W60F{"k": &f}, map[string]*W60N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W60F{&f}, []*W60N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W60F{f}, &[1]W60N{nn}},
		)
	}

	{
		f, nn := W61F{B: 1, in61F: &in61F{A: 2, Fn: func() {}}}, W61N{B: 1, in61N: &in61N{A: 2, Fn: func() {}}}
		name := "W61-value-func-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W61F{"k": {f}}, map[string][]W61N{"k": {nn}}},
		)
	}

	{
		f, nn := W61F{B: 1}, W61N{B: 1}
		name := "W61-value-func-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W61F{"k": {f}}, map[string][]W61N{"k": {nn}}},
		)
	}

	{
		f, nn := W62F{B: 1, in62F: &in62F{A: 2, Fn: func() {}}}, W62N{B: 1, in62N: &in62N{A: 2, Fn: func() {}}}
		name := "W62-ptrval-func-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W62F{"k": &f}, map[string]*W62N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W62F{&f}, []*W62N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W62F{f}, &[1]W62N{nn}},
		)
	}

	{
		f, nn := W62F{B: 1}, W62N{B: 1}
		name := "W62-ptrval-func-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W62F{"k": &f}, map[string]*W62N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W62F{&f}, []*W62N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W62F{f}, &[1]W62N{nn}},
		)
	}

	{
		f, nn := W63F{B: 1, in63F: &in63F{A: 2, Fn: func() {}}}, W63N{B: 1, in63N: &in63N{A: 2, Fn: func() {}}}
		name := "W63-value-func-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W63F{"k": {f}}, map[string][]W63N{"k": {nn}}},
		)
	}

	{
		f, nn := W63F{B: 1}, W63N{B: 1}
		name := "W63-value-func-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W63F{"k": {f}}, map[string][]W63N{"k": {nn}}},
		)
	}

	{
		f, nn := W64F{B: 1, in64F: &in64F{A: 2, Fn: func() {}}}, W64N{B: 1, in64N: &in64N{A: 2, Fn: func() {}}}
		name := "W64-ptrval-func-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W64F{"k": &f}, map[string]*W64N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W64F{&f}, []*W64N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W64F{f}, &[1]W64N{nn}},
		)
	}

	{
		f, nn := W64F{B: 1}, W64N{B: 1}
		name := "W64-ptrval-func-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W64F{"k": &f}, map[string]*W64N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W64F{&f}, []*W64N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W64F{f}, &[1]W64N{nn}},
		)
	}

	{
		f, nn := W65F{B: 1, in65F: &in65F{A: 2, Fn: func() {}}}, W65N{B: 1, in65N: &in65N{A: 2, Fn: func() {}}}
		name := "W65-value-func-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W65F{"k": {f}}, map[string][]W65N{"k": {nn}}},
		)
	}

	{
		f, nn := W65F{B: 1}, W65N{B: 1}
		name := "W65-value-func-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W65F{"k": {f}}, map[string][]W65N{"k": {nn}}},
		)
	}

	{
		f, nn := W66F{B: 1, in66F: &in66F{A: 2, Fn: func() {}}}, W66N{B: 1, in66N: &in66N{A: 2, Fn: func() {}}}
		name := "W66-ptrval-func-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W66F{"k": &f}, map[string]*W66N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W66F{&f}, []*W66N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W66F{f}, &[1]W66N{nn}},
		)
	}

	{
		f, nn := W66F{B: 1}, W66N{B: 1}
		name := "W66-ptrval-func-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W66F{"k": &f}, map[string]*W66N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W66F{&f}, []*W66N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W66F{f}, &[1]W66N{nn}},
		)
	}

	{
		f, nn := W67F{B: 1, in67F: &in67F{A: 2, Fn: make(chan int)}}, W67N{B: 1, in67N: &in67N{A: 2, Fn: make(chan int)}}
		name := "W67-value-chan-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W67F{"k": {f}}, map[string][]W67N{"k": {nn}}},
		)
	}

	{
		f, nn := W67F{B: 1}, W67N{B: 1}
		name := "W67-value-chan-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W67F{"k": {f}}, map[string][]W67N{"k": {nn}}},
		)
	}

	{
		f, nn := W68F{B: 1, in68F: &in68F{A: 2, Fn: make(chan int)}}, W68N{B: 1, in68N: &in68N{A: 2, Fn: make(chan int)}}
		name := "W68-ptrval-chan-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W68F{"k": &f}, map[string]*W68N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W68F{&f}, []*W68N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W68F{f}, &[1]W68N{nn}},
		)
	}

	{
		f, nn := W68F{B: 1}, W68N{B: 1}
		name := "W68-ptrval-chan-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W68F{"k": &f}, map[string]*W68N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W68F{&f}, []*W68N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W68F{f}, &[1]W68N{nn}},
		)
	}

	{
		f, nn := W69F{B: 1, in69F: &in69F{A: 2, Fn: make(chan int)}}, W69N{B: 1, in69N: &in69N{A: 2, Fn: make(chan int)}}
		name := "W69-value-chan-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W69F{"k": {f}}, map[string][]W69N{"k": {nn}}},
		)
	}

	{
		f, nn := W69F{B: 1}, W69N{B: 1}
		name := "W69-value-chan-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W69F{"k": {f}}, map[string][]W69N{"k": {nn}}},
		)
	}

	{
		f, nn := W70F{B: 1, in70F: &in70F{A: 2, Fn: make(chan int)}}, W70N{B: 1, in70N: &in70N{A: 2, Fn: make(chan int)}}
		name := "W70-ptrval-chan-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W70F{"k": &f}, map[string]*W70N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W70F{&f}, []*W70N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W70F{f}, &[1]W70N{nn}},
		)
	}

	{
		f, nn := W70F{B: 1}, W70N{B: 1}
		name := "W70-ptrval-chan-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W70F{"k": &f}, map[string]*W70N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W70F{&f}, []*W70N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W70F{f}, &[1]W70N{nn}},
		)
	}

	{
		f, nn := W71F{B: 1, in71F: &in71F{A: 2, Fn: make(chan int)}}, W71N{B: 1, in71N: &in71N{A: 2, Fn: make(chan int)}}
		name := "W71-value-chan-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W71F{"k": {f}}, map[string][]W71N{"k": {nn}}},
		)
	}

	{
		f, nn := W71F{B: 1}, W71N{B: 1}
		name := "W71-value-chan-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W71F{"k": {f}}, map[string][]W71N{"k": {nn}}},
		)
	}

	{
		f, nn := W72F{B: 1, in72F: &in72F{A: 2, Fn: make(chan int)}}, W72N{B: 1, in72N: &in72N{A: 2, Fn: make(chan int)}}
		name := "W72-ptrval-chan-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W72F{"k": &f}, map[string]*W72N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W72F{&f}, []*W72N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W72F{f}, &[1]W72N{nn}},
		)
	}

	{
		f, nn := W72F{B: 1}, W72N{B: 1}
		name := "W72-ptrval-chan-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W72F{"k": &f}, map[string]*W72N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W72F{&f}, []*W72N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W72F{f}, &[1]W72N{nn}},
		)
	}

	{
		f, nn := W73F{B: 1, in73F: &in73F{A: 2, Fn: func() {}}}, W73N{B: 1, in73N: &in73N{A: 2, Fn: func() {}}}
		name := "W73-value-ifacefn-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W73F{"k": {f}}, map[string][]W73N{"k": {nn}}},
		)
	}

	{
		f, nn := W73F{B: 1}, W73N{B: 1}
		name := "W73-value-ifacefn-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W73F{"k": {f}}, map[string][]W73N{"k": {nn}}},
		)
	}

	{
		f, nn := W74F{B: 1, in74F: &in74F{A: 2, Fn: func() {}}}, W74N{B: 1, in74N: &in74N{A: 2, Fn: func() {}}}
		name := "W74-ptrval-ifacefn-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W74F{"k": &f}, map[string]*W74N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W74F{&f}, []*W74N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W74F{f}, &[1]W74N{nn}},
		)
	}

	{
		f, nn := W74F{B: 1}, W74N{B: 1}
		name := "W74-ptrval-ifacefn-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W74F{"k": &f}, map[string]*W74N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W74F{&f}, []*W74N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W74F{f}, &[1]W74N{nn}},
		)
	}

	{
		f, nn := W75F{B: 1, in75F: &in75F{A: 2, Fn: func() {}}}, W75N{B: 1, in75N: &in75N{A: 2, Fn: func() {}}}
		name := "W75-value-ifacefn-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W75F{"k": {f}}, map[string][]W75N{"k": {nn}}},
		)
	}

	{
		f, nn := W75F{B: 1}, W75N{B: 1}
		name := "W75-value-ifacefn-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W75F{"k": {f}}, map[string][]W75N{"k": {nn}}},
		)
	}

	{
		f, nn := W76F{B: 1, in76F: &in76F{A: 2, Fn: func() {}}}, W76N{B: 1, in76N: &in76N{A: 2, Fn: func() {}}}
		name := "W76-ptrval-ifacefn-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W76F{"k": &f}, map[string]*W76N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W76F{&f}, []*W76N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W76F{f}, &[1]W76N{nn}},
		)
	}

	{
		f, nn := W76F{B: 1}, W76N{B: 1}
		name := "W76-ptrval-ifacefn-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W76F{"k": &f}, map[string]*W76N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W76F{&f}, []*W76N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W76F{f}, &[1]W76N{nn}},
		)
	}

	{
		f, nn := W77F{B: 1, in77F: &in77F{A: 2, Fn: func() {}}}, W77N{B: 1, in77N: &in77N{A: 2, Fn: func() {}}}
		name := "W77-value-ifacefn-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W77F{"k": {f}}, map[string][]W77N{"k": {nn}}},
		)
	}

	{
		f, nn := W77F{B: 1}, W77N{B: 1}
		name := "W77-value-ifacefn-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W77F{"k": {f}}, map[string][]W77N{"k": {nn}}},
		)
	}

	{
		f, nn := W78F{B: 1, in78F: &in78F{A: 2, Fn: func() {}}}, W78N{B: 1, in78N: &in78N{A: 2, Fn: func() {}}}
		name := "W78-ptrval-ifacefn-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W78F{"k": &f}, map[string]*W78N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W78F{&f}, []*W78N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W78F{f}, &[1]W78N{nn}},
		)
	}

	{
		f, nn := W78F{B: 1}, W78N{B: 1}
		name := "W78-ptrval-ifacefn-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W78F{"k": &f}, map[string]*W78N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W78F{&f}, []*W78N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W78F{f}, &[1]W78N{nn}},
		)
	}

	{
		f, nn := W79F{B: 1, in79F: &in79F{A: 2, Fn: 3}}, W79N{B: 1, in79N: &in79N{A: 2, Fn: 3}}
		name := "W79-value-plain-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W79F{"k": {f}}, map[string][]W79N{"k": {nn}}},
		)
	}

	{
		f, nn := W79F{B: 1}, W79N{B: 1}
		name := "W79-value-plain-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W79F{"k": {f}}, map[string][]W79N{"k": {nn}}},
		)
	}

	{
		f, nn := W80F{B: 1, in80F: &in80F{A: 2, Fn: 3}}, W80N{B: 1, in80N: &in80N{A: 2, Fn: 3}}
		name := "W80-ptrval-plain-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W80F{"k": &f}, map[string]*W80N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W80F{&f}, []*W80N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W80F{f}, &[1]W80N{nn}},
		)
	}

	{
		f, nn := W80F{B: 1}, W80N{B: 1}
		name := "W80-ptrval-plain-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W80F{"k": &f}, map[string]*W80N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W80F{&f}, []*W80N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W80F{f}, &[1]W80N{nn}},
		)
	}

	{
		f, nn := W81F{B: 1, in81F: &in81F{A: 2, Fn: 3}}, W81N{B: 1, in81N: &in81N{A: 2, Fn: 3}}
		name := "W81-value-plain-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W81F{"k": {f}}, map[string][]W81N{"k": {nn}}},
		)
	}

	{
		f, nn := W81F{B: 1}, W81N{B: 1}
		name := "W81-value-plain-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W81F{"k": {f}}, map[string][]W81N{"k": {nn}}},
		)
	}

	{
		f, nn := W82F{B: 1, in82F: &in82F{A: 2, Fn: 3}}, W82N{B: 1, in82N: &in82N{A: 2, Fn: 3}}
		name := "W82-ptrval-plain-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W82F{"k": &f}, map[string]*W82N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W82F{&f}, []*W82N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W82F{f}, &[1]W82N{nn}},
		)
	}

	{
		f, nn := W82F{B: 1}, W82N{B: 1}
		name := "W82-ptrval-plain-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W82F{"k": &f}, map[string]*W82N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W82F{&f}, []*W82N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W82F{f}, &[1]W82N{nn}},
		)
	}

	{
		f, nn := W83F{B: 1, in83F: &in83F{A: 2, Fn: 3}}, W83N{B: 1, in83N: &in83N{A: 2, Fn: 3}}
		name := "W83-value-plain-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W83F{"k": {f}}, map[string][]W83N{"k": {nn}}},
		)
	}

	{
		f, nn := W83F{B: 1}, W83N{B: 1}
		name := "W83-value-plain-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W83F{"k": {f}}, map[string][]W83N{"k": {nn}}},
		)
	}

	{
		f, nn := W84F{B: 1, in84F: &in84F{A: 2, Fn: 3}}, W84N{B: 1, in84N: &in84N{A: 2, Fn: 3}}
		name := "W84-ptrval-plain-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W84F{"k": &f}, map[string]*W84N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W84F{&f}, []*W84N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W84F{f}, &[1]W84N{nn}},
		)
	}

	{
		f, nn := W84F{B: 1}, W84N{B: 1}
		name := "W84-ptrval-plain-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W84F{"k": &f}, map[string]*W84N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W84F{&f}, []*W84N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W84F{f}, &[1]W84N{nn}},
		)
	}

	{
		f, nn := W85F{B: 1, in85F: &in85F{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}, W85N{B: 1, in85N: &in85N{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}
		name := "W85-value-ptrfn-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W85F{"k": {f}}, map[string][]W85N{"k": {nn}}},
		)
	}

	{
		f, nn := W85F{B: 1}, W85N{B: 1}
		name := "W85-value-ptrfn-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W85F{"k": {f}}, map[string][]W85N{"k": {nn}}},
		)
	}

	{
		f, nn := W86F{B: 1, in86F: &in86F{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}, W86N{B: 1, in86N: &in86N{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}
		name := "W86-ptrval-ptrfn-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W86F{"k": &f}, map[string]*W86N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W86F{&f}, []*W86N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W86F{f}, &[1]W86N{nn}},
		)
	}

	{
		f, nn := W86F{B: 1}, W86N{B: 1}
		name := "W86-ptrval-ptrfn-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W86F{"k": &f}, map[string]*W86N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W86F{&f}, []*W86N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W86F{f}, &[1]W86N{nn}},
		)
	}

	{
		f, nn := W87F{B: 1, in87F: &in87F{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}, W87N{B: 1, in87N: &in87N{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}
		name := "W87-value-ptrfn-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W87F{"k": {f}}, map[string][]W87N{"k": {nn}}},
		)
	}

	{
		f, nn := W87F{B: 1}, W87N{B: 1}
		name := "W87-value-ptrfn-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W87F{"k": {f}}, map[string][]W87N{"k": {nn}}},
		)
	}

	{
		f, nn := W88F{B: 1, in88F: &in88F{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}, W88N{B: 1, in88N: &in88N{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}
		name := "W88-ptrval-ptrfn-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W88F{"k": &f}, map[string]*W88N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W88F{&f}, []*W88N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W88F{f}, &[1]W88N{nn}},
		)
	}

	{
		f, nn := W88F{B: 1}, W88N{B: 1}
		name := "W88-ptrval-ptrfn-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W88F{"k": &f}, map[string]*W88N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W88F{&f}, []*W88N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W88F{f}, &[1]W88N{nn}},
		)
	}

	{
		f, nn := W89F{B: 1, in89F: &in89F{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}, W89N{B: 1, in89N: &in89N{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}
		name := "W89-value-ptrfn-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W89F{"k": {f}}, map[string][]W89N{"k": {nn}}},
		)
	}

	{
		f, nn := W89F{B: 1}, W89N{B: 1}
		name := "W89-value-ptrfn-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W89F{"k": {f}}, map[string][]W89N{"k": {nn}}},
		)
	}

	{
		f, nn := W90F{B: 1, in90F: &in90F{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}, W90N{B: 1, in90N: &in90N{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}
		name := "W90-ptrval-ptrfn-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W90F{"k": &f}, map[string]*W90N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W90F{&f}, []*W90N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W90F{f}, &[1]W90N{nn}},
		)
	}

	{
		f, nn := W90F{B: 1}, W90N{B: 1}
		name := "W90-ptrval-ptrfn-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W90F{"k": &f}, map[string]*W90N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W90F{&f}, []*W90N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W90F{f}, &[1]W90N{nn}},
		)
	}

	{
		f, nn := W91F{B: 1, In91F: &In91F{A: 2, Fn: func() {}}}, W91N{B: 1, In91N: &In91N{A: 2, Fn: func() {}}}
		name := "W91-value-func-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W91F{"k": {f}}, map[string][]W91N{"k": {nn}}},
		)
	}

	{
		f, nn := W91F{B: 1}, W91N{B: 1}
		name := "W91-value-func-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W91F{"k": {f}}, map[string][]W91N{"k": {nn}}},
		)
	}

	{
		f, nn := W92F{B: 1, In92F: &In92F{A: 2, Fn: func() {}}}, W92N{B: 1, In92N: &In92N{A: 2, Fn: func() {}}}
		name := "W92-ptrval-func-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W92F{"k": &f}, map[string]*W92N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W92F{&f}, []*W92N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W92F{f}, &[1]W92N{nn}},
		)
	}

	{
		f, nn := W92F{B: 1}, W92N{B: 1}
		name := "W92-ptrval-func-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W92F{"k": &f}, map[string]*W92N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W92F{&f}, []*W92N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W92F{f}, &[1]W92N{nn}},
		)
	}

	{
		f, nn := W93F{B: 1, In93F: &In93F{A: 2, Fn: func() {}}}, W93N{B: 1, In93N: &In93N{A: 2, Fn: func() {}}}
		name := "W93-value-func-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W93F{"k": {f}}, map[string][]W93N{"k": {nn}}},
		)
	}

	{
		f, nn := W93F{B: 1}, W93N{B: 1}
		name := "W93-value-func-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W93F{"k": {f}}, map[string][]W93N{"k": {nn}}},
		)
	}

	{
		f, nn := W94F{B: 1, In94F: &In94F{A: 2, Fn: func() {}}}, W94N{B: 1, In94N: &In94N{A: 2, Fn: func() {}}}
		name := "W94-ptrval-func-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W94F{"k": &f}, map[string]*W94N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W94F{&f}, []*W94N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W94F{f}, &[1]W94N{nn}},
		)
	}

	{
		f, nn := W94F{B: 1}, W94N{B: 1}
		name := "W94-ptrval-func-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W94F{"k": &f}, map[string]*W94N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W94F{&f}, []*W94N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W94F{f}, &[1]W94N{nn}},
		)
	}

	{
		f, nn := W95F{B: 1, In95F: &In95F{A: 2, Fn: func() {}}}, W95N{B: 1, In95N: &In95N{A: 2, Fn: func() {}}}
		name := "W95-value-func-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W95F{"k": {f}}, map[string][]W95N{"k": {nn}}},
		)
	}

	{
		f, nn := W95F{B: 1}, W95N{B: 1}
		name := "W95-value-func-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W95F{"k": {f}}, map[string][]W95N{"k": {nn}}},
		)
	}

	{
		f, nn := W96F{B: 1, In96F: &In96F{A: 2, Fn: func() {}}}, W96N{B: 1, In96N: &In96N{A: 2, Fn: func() {}}}
		name := "W96-ptrval-func-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W96F{"k": &f}, map[string]*W96N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W96F{&f}, []*W96N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W96F{f}, &[1]W96N{nn}},
		)
	}

	{
		f, nn := W96F{B: 1}, W96N{B: 1}
		name := "W96-ptrval-func-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W96F{"k": &f}, map[string]*W96N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W96F{&f}, []*W96N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W96F{f}, &[1]W96N{nn}},
		)
	}

	{
		f, nn := W97F{B: 1, In97F: &In97F{A: 2, Fn: make(chan int)}}, W97N{B: 1, In97N: &In97N{A: 2, Fn: make(chan int)}}
		name := "W97-value-chan-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W97F{"k": {f}}, map[string][]W97N{"k": {nn}}},
		)
	}

	{
		f, nn := W97F{B: 1}, W97N{B: 1}
		name := "W97-value-chan-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W97F{"k": {f}}, map[string][]W97N{"k": {nn}}},
		)
	}

	{
		f, nn := W98F{B: 1, In98F: &In98F{A: 2, Fn: make(chan int)}}, W98N{B: 1, In98N: &In98N{A: 2, Fn: make(chan int)}}
		name := "W98-ptrval-chan-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W98F{"k": &f}, map[string]*W98N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W98F{&f}, []*W98N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W98F{f}, &[1]W98N{nn}},
		)
	}

	{
		f, nn := W98F{B: 1}, W98N{B: 1}
		name := "W98-ptrval-chan-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W98F{"k": &f}, map[string]*W98N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W98F{&f}, []*W98N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W98F{f}, &[1]W98N{nn}},
		)
	}

	{
		f, nn := W99F{B: 1, In99F: &In99F{A: 2, Fn: make(chan int)}}, W99N{B: 1, In99N: &In99N{A: 2, Fn: make(chan int)}}
		name := "W99-value-chan-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W99F{"k": {f}}, map[string][]W99N{"k": {nn}}},
		)
	}

	{
		f, nn := W99F{B: 1}, W99N{B: 1}
		name := "W99-value-chan-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W99F{"k": {f}}, map[string][]W99N{"k": {nn}}},
		)
	}

	{
		f, nn := W100F{B: 1, In100F: &In100F{A: 2, Fn: make(chan int)}}, W100N{B: 1, In100N: &In100N{A: 2, Fn: make(chan int)}}
		name := "W100-ptrval-chan-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W100F{"k": &f}, map[string]*W100N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W100F{&f}, []*W100N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W100F{f}, &[1]W100N{nn}},
		)
	}

	{
		f, nn := W100F{B: 1}, W100N{B: 1}
		name := "W100-ptrval-chan-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W100F{"k": &f}, map[string]*W100N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W100F{&f}, []*W100N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W100F{f}, &[1]W100N{nn}},
		)
	}

	{
		f, nn := W101F{B: 1, In101F: &In101F{A: 2, Fn: make(chan int)}}, W101N{B: 1, In101N: &In101N{A: 2, Fn: make(chan int)}}
		name := "W101-value-chan-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W101F{"k": {f}}, map[string][]W101N{"k": {nn}}},
		)
	}

	{
		f, nn := W101F{B: 1}, W101N{B: 1}
		name := "W101-value-chan-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W101F{"k": {f}}, map[string][]W101N{"k": {nn}}},
		)
	}

	{
		f, nn := W102F{B: 1, In102F: &In102F{A: 2, Fn: make(chan int)}}, W102N{B: 1, In102N: &In102N{A: 2, Fn: make(chan int)}}
		name := "W102-ptrval-chan-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W102F{"k": &f}, map[string]*W102N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W102F{&f}, []*W102N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W102F{f}, &[1]W102N{nn}},
		)
	}

	{
		f, nn := W102F{B: 1}, W102N{B: 1}
		name := "W102-ptrval-chan-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W102F{"k": &f}, map[string]*W102N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W102F{&f}, []*W102N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W102F{f}, &[1]W102N{nn}},
		)
	}

	{
		f, nn := W103F{B: 1, In103F: &In103F{A: 2, Fn: func() {}}}, W103N{B: 1, In103N: &In103N{A: 2, Fn: func() {}}}
		name := "W103-value-ifacefn-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W103F{"k": {f}}, map[string][]W103N{"k": {nn}}},
		)
	}

	{
		f, nn := W103F{B: 1}, W103N{B: 1}
		name := "W103-value-ifacefn-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W103F{"k": {f}}, map[string][]W103N{"k": {nn}}},
		)
	}

	{
		f, nn := W104F{B: 1, In104F: &In104F{A: 2, Fn: func() {}}}, W104N{B: 1, In104N: &In104N{A: 2, Fn: func() {}}}
		name := "W104-ptrval-ifacefn-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W104F{"k": &f}, map[string]*W104N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W104F{&f}, []*W104N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W104F{f}, &[1]W104N{nn}},
		)
	}

	{
		f, nn := W104F{B: 1}, W104N{B: 1}
		name := "W104-ptrval-ifacefn-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W104F{"k": &f}, map[string]*W104N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W104F{&f}, []*W104N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W104F{f}, &[1]W104N{nn}},
		)
	}

	{
		f, nn := W105F{B: 1, In105F: &In105F{A: 2, Fn: func() {}}}, W105N{B: 1, In105N: &In105N{A: 2, Fn: func() {}}}
		name := "W105-value-ifacefn-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W105F{"k": {f}}, map[string][]W105N{"k": {nn}}},
		)
	}

	{
		f, nn := W105F{B: 1}, W105N{B: 1}
		name := "W105-value-ifacefn-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W105F{"k": {f}}, map[string][]W105N{"k": {nn}}},
		)
	}

	{
		f, nn := W106F{B: 1, In106F: &In106F{A: 2, Fn: func() {}}}, W106N{B: 1, In106N: &In106N{A: 2, Fn: func() {}}}
		name := "W106-ptrval-ifacefn-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W106F{"k": &f}, map[string]*W106N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W106F{&f}, []*W106N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W106F{f}, &[1]W106N{nn}},
		)
	}

	{
		f, nn := W106F{B: 1}, W106N{B: 1}
		name := "W106-ptrval-ifacefn-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W106F{"k": &f}, map[string]*W106N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W106F{&f}, []*W106N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W106F{f}, &[1]W106N{nn}},
		)
	}

	{
		f, nn := W107F{B: 1, In107F: &In107F{A: 2, Fn: func() {}}}, W107N{B: 1, In107N: &In107N{A: 2, Fn: func() {}}}
		name := "W107-value-ifacefn-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W107F{"k": {f}}, map[string][]W107N{"k": {nn}}},
		)
	}

	{
		f, nn := W107F{B: 1}, W107N{B: 1}
		name := "W107-value-ifacefn-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W107F{"k": {f}}, map[string][]W107N{"k": {nn}}},
		)
	}

	{
		f, nn := W108F{B: 1, In108F: &In108F{A: 2, Fn: func() {}}}, W108N{B: 1, In108N: &In108N{A: 2, Fn: func() {}}}
		name := "W108-ptrval-ifacefn-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W108F{"k": &f}, map[string]*W108N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W108F{&f}, []*W108N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W108F{f}, &[1]W108N{nn}},
		)
	}

	{
		f, nn := W108F{B: 1}, W108N{B: 1}
		name := "W108-ptrval-ifacefn-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W108F{"k": &f}, map[string]*W108N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W108F{&f}, []*W108N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W108F{f}, &[1]W108N{nn}},
		)
	}

	{
		f, nn := W109F{B: 1, In109F: &In109F{A: 2, Fn: 3}}, W109N{B: 1, In109N: &In109N{A: 2, Fn: 3}}
		name := "W109-value-plain-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W109F{"k": {f}}, map[string][]W109N{"k": {nn}}},
		)
	}

	{
		f, nn := W109F{B: 1}, W109N{B: 1}
		name := "W109-value-plain-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W109F{"k": {f}}, map[string][]W109N{"k": {nn}}},
		)
	}

	{
		f, nn := W110F{B: 1, In110F: &In110F{A: 2, Fn: 3}}, W110N{B: 1, In110N: &In110N{A: 2, Fn: 3}}
		name := "W110-ptrval-plain-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W110F{"k": &f}, map[string]*W110N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W110F{&f}, []*W110N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W110F{f}, &[1]W110N{nn}},
		)
	}

	{
		f, nn := W110F{B: 1}, W110N{B: 1}
		name := "W110-ptrval-plain-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W110F{"k": &f}, map[string]*W110N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W110F{&f}, []*W110N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W110F{f}, &[1]W110N{nn}},
		)
	}

	{
		f, nn := W111F{B: 1, In111F: &In111F{A: 2, Fn: 3}}, W111N{B: 1, In111N: &In111N{A: 2, Fn: 3}}
		name := "W111-value-plain-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W111F{"k": {f}}, map[string][]W111N{"k": {nn}}},
		)
	}

	{
		f, nn := W111F{B: 1}, W111N{B: 1}
		name := "W111-value-plain-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W111F{"k": {f}}, map[string][]W111N{"k": {nn}}},
		)
	}

	{
		f, nn := W112F{B: 1, In112F: &In112F{A: 2, Fn: 3}}, W112N{B: 1, In112N: &In112N{A: 2, Fn: 3}}
		name := "W112-ptrval-plain-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W112F{"k": &f}, map[string]*W112N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W112F{&f}, []*W112N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W112F{f}, &[1]W112N{nn}},
		)
	}

	{
		f, nn := W112F{B: 1}, W112N{B: 1}
		name := "W112-ptrval-plain-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W112F{"k": &f}, map[string]*W112N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W112F{&f}, []*W112N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W112F{f}, &[1]W112N{nn}},
		)
	}

	{
		f, nn := W113F{B: 1, In113F: &In113F{A: 2, Fn: 3}}, W113N{B: 1, In113N: &In113N{A: 2, Fn: 3}}
		name := "W113-value-plain-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W113F{"k": {f}}, map[string][]W113N{"k": {nn}}},
		)
	}

	{
		f, nn := W113F{B: 1}, W113N{B: 1}
		name := "W113-value-plain-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W113F{"k": {f}}, map[string][]W113N{"k": {nn}}},
		)
	}

	{
		f, nn := W114F{B: 1, In114F: &In114F{A: 2, Fn: 3}}, W114N{B: 1, In114N: &In114N{A: 2, Fn: 3}}
		name := "W114-ptrval-plain-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W114F{"k": &f}, map[string]*W114N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W114F{&f}, []*W114N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W114F{f}, &[1]W114N{nn}},
		)
	}

	{
		f, nn := W114F{B: 1}, W114N{B: 1}
		name := "W114-ptrval-plain-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W114F{"k": &f}, map[string]*W114N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W114F{&f}, []*W114N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W114F{f}, &[1]W114N{nn}},
		)
	}

	{
		f, nn := W115F{B: 1, In115F: &In115F{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}, W115N{B: 1, In115N: &In115N{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}
		name := "W115-value-ptrfn-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W115F{"k": {f}}, map[string][]W115N{"k": {nn}}},
		)
	}

	{
		f, nn := W115F{B: 1}, W115N{B: 1}
		name := "W115-value-ptrfn-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W115F{"k": {f}}, map[string][]W115N{"k": {nn}}},
		)
	}

	{
		f, nn := W116F{B: 1, In116F: &In116F{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}, W116N{B: 1, In116N: &In116N{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}
		name := "W116-ptrval-ptrfn-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W116F{"k": &f}, map[string]*W116N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W116F{&f}, []*W116N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W116F{f}, &[1]W116N{nn}},
		)
	}

	{
		f, nn := W116F{B: 1}, W116N{B: 1}
		name := "W116-ptrval-ptrfn-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W116F{"k": &f}, map[string]*W116N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W116F{&f}, []*W116N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W116F{f}, &[1]W116N{nn}},
		)
	}

	{
		f, nn := W117F{B: 1, In117F: &In117F{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}, W117N{B: 1, In117N: &In117N{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}
		name := "W117-value-ptrfn-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W117F{"k": {f}}, map[string][]W117N{"k": {nn}}},
		)
	}

	{
		f, nn := W117F{B: 1}, W117N{B: 1}
		name := "W117-value-ptrfn-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W117F{"k": {f}}, map[string][]W117N{"k": {nn}}},
		)
	}

	{
		f, nn := W118F{B: 1, In118F: &In118F{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}, W118N{B: 1, In118N: &In118N{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}
		name := "W118-ptrval-ptrfn-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W118F{"k": &f}, map[string]*W118N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W118F{&f}, []*W118N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W118F{f}, &[1]W118N{nn}},
		)
	}

	{
		f, nn := W118F{B: 1}, W118N{B: 1}
		name := "W118-ptrval-ptrfn-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W118F{"k": &f}, map[string]*W118N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W118F{&f}, []*W118N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W118F{f}, &[1]W118N{nn}},
		)
	}

	{
		f, nn := W119F{B: 1, In119F: &In119F{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}, W119N{B: 1, In119N: &In119N{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}
		name := "W119-value-ptrfn-nil0"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W119F{"k": {f}}, map[string][]W119N{"k": {nn}}},
		)
	}

	{
		f, nn := W119F{B: 1}, W119N{B: 1}
		name := "W119-value-ptrfn-nil1"

		cs = append(cs,
			r116vCase{name + "/direct", f, nn},
			r116vCase{name + "/ptr", &f, &nn},
			r116vCase{name + "/map", map[string]interface{}{"k": f}, map[string]interface{}{"k": nn}},
			r116vCase{name + "/slice", []interface{}{f}, []interface{}{nn}},
			r116vCase{name + "/arr", [1]interface{}{f}, [1]interface{}{nn}},
			r116vCase{name + "/mapslice", map[string][]W119F{"k": {f}}, map[string][]W119N{"k": {nn}}},
		)
	}

	{
		f, nn := W120F{B: 1, In120F: &In120F{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}, W120N{B: 1, In120N: &In120N{A: 2, Fn: func() *func() { f := func() {}; return &f }()}}
		name := "W120-ptrval-ptrfn-nil0"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W120F{"k": &f}, map[string]*W120N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W120F{&f}, []*W120N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W120F{f}, &[1]W120N{nn}},
		)
	}

	{
		f, nn := W120F{B: 1}, W120N{B: 1}
		name := "W120-ptrval-ptrfn-nil1"

		cs = append(cs,
			r116vCase{name + "/ptrmap", map[string]*W120F{"k": &f}, map[string]*W120N{"k": &nn}},
			r116vCase{name + "/ptrslice", []*W120F{&f}, []*W120N{&nn}},
			r116vCase{name + "/ptrarr", &[1]W120F{f}, &[1]W120N{nn}},
		)
	}

	return cs
}

func TestR116verifyrevredactNeedsWalkDifferential(t *testing.T) {
	cs := r116vCases()
	for _, c := range cs {
		want, werr := json.Marshal(c.no)
		got, gerr := jsonstr.StdMarshalOmittingUnsupported(c.fn)
		if werr != nil || gerr != nil {
			t.Errorf("%s: errors want=%v got=%v", c.name, werr, gerr)
			continue
		}
		if string(want) != string(got) {
			t.Errorf("%s: got %s want %s", c.name, got, want)
		}
	}
	t.Logf("%d cases", len(cs))
}
