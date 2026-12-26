package cii

import (
	"strings"

	"github.com/invopop/gobl/bill"
	"github.com/invopop/gobl/catalogues/untdid"
	"github.com/invopop/gobl/cbc"
	"github.com/invopop/gobl/num"
	"github.com/invopop/gobl/org"
	"github.com/invopop/gobl/pay"
)

var paymentMeansMap = map[string]cbc.Key{
	"10": pay.MeansKeyCash,
	"20": pay.MeansKeyCheque,
	"30": pay.MeansKeyCreditTransfer,
	"42": pay.MeansKeyDebitTransfer,
	"48": pay.MeansKeyCard,
	"49": pay.MeansKeyDirectDebit,
	"58": pay.MeansKeyCreditTransfer.With(pay.MeansKeySEPA),
	"59": pay.MeansKeyDirectDebit.With(pay.MeansKeySEPA),
}

func goblNewPaymentDetails(stlm *Settlement) (*bill.PaymentDetails, error) {
	pymt := &bill.PaymentDetails{}

	if stlm.Payee != nil && stlm.Payee.Name != "" {
		payee := &org.Party{Name: cleanString(stlm.Payee.Name)}
		if stlm.Payee.PostalTradeAddress != nil {
			payee.Addresses = []*org.Address{
				goblNewAddress(stlm.Payee.PostalTradeAddress),
			}
		}
		pymt.Payee = payee
	}
	if len(stlm.PaymentTerms) > 0 {
		terms, err := goblNewTerms(stlm)
		if err != nil {
			return nil, err
		}
		pymt.Terms = terms
	}

	if len(stlm.PaymentMeans) > 0 {
		inst := goblNewInstructions(stlm)
		if stlm.PaymentMeans[0].TypeCode != "1" || hasInstructionDetails(inst) {
			pymt.Instructions = inst
		}
	}

	if len(stlm.Advance) > 0 {
		for _, ap := range stlm.Advance {
			if ap.Amount == "" {
				continue
			}
			amt, err := num.AmountFromString(ap.Amount)
			if err != nil {
				return nil, err
			}
			a := &pay.Record{
				Amount: amt,
			}
			if ap.Date != nil && ap.Date.DateFormat != nil {
				advancePaymentReceivedDateTime, err := parseDate(ap.Date.DateFormat.Value)
				if err != nil {
					return nil, err
				}
				a.Date = &advancePaymentReceivedDateTime
			}
			pymt.Advances = append(pymt.Advances, a)
		}
	} else if stlm.Summary != nil && stlm.Summary.TotalPrepaidAmount != "" {
		// Fake an advanced payment so the totals will be re-calculated correctly
		amt, err := num.AmountFromString(stlm.Summary.TotalPrepaidAmount)
		if err != nil {
			return nil, err
		}
		a := &pay.Record{
			Amount: amt,
		}
		pymt.Advances = append(pymt.Advances, a)
	}

	if pymt.Payee == nil &&
		pymt.Payer == nil &&
		pymt.Terms == nil &&
		pymt.Instructions == nil &&
		len(pymt.Advances) == 0 {
		return nil, nil
	}

	return pymt, nil
}

func goblNewTerms(settlement *Settlement) (*pay.Terms, error) {
	terms := &pay.Terms{}
	var dates []*pay.DueDate

	for _, term := range settlement.PaymentTerms {
		if term.Description != "" {
			if terms.Notes != "" {
				terms.Notes = strings.Join([]string{terms.Notes, term.Description}, ". ")
			} else {
				terms.Notes = cleanString(term.Description)
			}
		}

		if term.DueDate != nil && term.DueDate.DateFormat != nil {
			dueDateTime, err := parseDate(term.DueDate.DateFormat.Value)
			if err != nil {
				return nil, err
			}
			dd := &pay.DueDate{
				Date: &dueDateTime,
			}
			if term.Amount != "" {
				amt, err := num.AmountFromString(term.Amount)
				if err != nil {
					return nil, err
				}
				dd.Amount = &amt
			} else if term.Percent != "" {
				p, err := num.PercentageFromString(term.Percent)
				if err != nil {
					return nil, err
				}
				dd.Percent = &p
			}
			dates = append(dates, dd)
		}
	}

	terms.DueDates = dates

	// If there's only one due date, set its percent to 100. Since GOBL v0.505
	// a due date need not carry an amount, so the absent case is a nil one.
	if len(terms.DueDates) == 1 &&
		(terms.DueDates[0].Amount == nil || terms.DueDates[0].Amount.IsZero()) &&
		terms.DueDates[0].Percent == nil {
		percent, err := num.PercentageFromString("100%")
		if err != nil {
			return nil, err
		}
		terms.DueDates[0].Percent = &percent
	}

	if len(terms.DueDates) == 0 &&
		terms.Notes == "" &&
		terms.Key == "" &&
		terms.Ext.Len() == 0 {
		return nil, nil
	}

	return terms, nil
}

func hasInstructionDetails(inst *pay.Instructions) bool {
	return inst.Ref != "" ||
		inst.Detail != "" ||
		inst.Card != nil ||
		len(inst.CreditTransfer) > 0 ||
		inst.DirectDebit != nil
}

func goblNewInstructions(stlm *Settlement) *pay.Instructions {
	pm := stlm.PaymentMeans[0]
	inst := &pay.Instructions{
		Key: goblPaymentMeansCode(pm.TypeCode),
	}
	inst.Ext = inst.Ext.Set(untdid.ExtKeyPaymentMeans, cbc.Code(pm.TypeCode))

	// BT-83: Payment reference
	if stlm.PaymentReference != "" {
		inst.Ref = cbc.Code(stlm.PaymentReference)
	}

	if pm.Information != "" {
		inst.Detail = cleanString(pm.Information)
	}

	if pm.Card != nil && (pm.Card.ID != "" || pm.Card.Name != "") {
		card := pm.Card
		inst.Card = &pay.Card{}
		if len(card.ID) >= 4 {
			inst.Card.Last4 = card.ID[len(card.ID)-4:]
		} else {
			inst.Card.Last4 = card.ID
		}
		if card.Name != "" {
			inst.Card.Holder = cleanString(card.Name)
		}
	}

	if pm.Creditor != nil {
		ac := pm.Creditor
		ct := new(pay.CreditTransfer)
		if ac.IBAN != "" {
			ct.IBAN = cbc.Code(ac.IBAN)
		}
		if ac.Name != "" {
			ct.Name = cleanString(ac.Name)
		}
		if ac.Number != "" {
			ct.Number = cbc.Code(ac.Number)
		}
		if pm.CreditorInstitution != nil && pm.CreditorInstitution.BIC != "" {
			ct.BIC = cbc.Code(pm.CreditorInstitution.BIC)
		}
		if ct.IBAN != "" || ct.Name != "" || ct.Number != "" || ct.BIC != "" {
			inst.CreditTransfer = append(inst.CreditTransfer, ct)
		}
	}

	// BT-89, BT-90, BT-91: Direct debit details
	dd := goblNewDirectDebit(stlm)
	if dd != nil {
		inst.DirectDebit = dd
	}

	return inst
}

func goblNewDirectDebit(stlm *Settlement) *pay.DirectDebit {
	dd := &pay.DirectDebit{}
	hasData := false

	// BT-89: Direct debit mandate ID (from payment terms)
	for _, term := range stlm.PaymentTerms {
		if term.Mandate != "" {
			dd.Ref = cbc.Code(term.Mandate)
			hasData = true
			break
		}
	}

	// BT-90: Creditor reference ID
	if stlm.CreditorRefID != "" {
		dd.Creditor = stlm.CreditorRefID
		hasData = true
	}

	// BT-91: Debtor account IBAN
	if len(stlm.PaymentMeans) > 0 && stlm.PaymentMeans[0].Debtor != nil && stlm.PaymentMeans[0].Debtor.IBAN != "" {
		dd.Account = stlm.PaymentMeans[0].Debtor.IBAN
		hasData = true
	}

	if !hasData {
		return nil
	}
	return dd
}

// paymentMeansCode maps a CII payment means to a GOBL equivalent
// Source https://unece.org/fileadmin/DAM/trade/untdid/d16b/tred/tred4461.htm
func goblPaymentMeansCode(code string) cbc.Key {
	if val, ok := paymentMeansMap[code]; ok {
		return val
	}
	return pay.MeansKeyAny
}
